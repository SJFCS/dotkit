//go:build !windows

package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestApplyInterruptCancelsPackageAndReleasesLock(t *testing.T) {
	isolateCLIConfig(t)
	base := t.TempDir()
	root := createRepo(t, filepath.Join(base, "repo"), `- name: app
  packages:
    - test: slowpkg
`, "", "")
	marker := filepath.Join(base, "install-started")
	manager := filepath.Join(base, "manager.sh")
	managerScript := fmt.Sprintf(`#!/bin/sh
set -eu
case "$1" in
  check)
    exit 1
    ;;
  install)
    : > %q
    exec sleep 10
    ;;
esac
`, marker)
	if err := os.WriteFile(manager, []byte(managerScript), 0o755); err != nil {
		t.Fatal(err)
	}
	configYAML := fmt.Sprintf(`project:
  applications_dir: .dotkit/applications
  hosts_dir: .dotkit/hosts
  hooks_dir: .dotkit/hooks
  state_dir: .dotkit/.state
package_managers:
  strategy: priority
  platforms:
    linux: [test]
  managers:
    test:
      executable: %q
      commands:
        installed:
          - "$executable"
          - check
          - "$package"
        install:
          - "$executable"
          - install
          - "$package"
config:
  default_mod: symlink
  backup_existing: true
  overwrite: true
  backup_suffix: ".dotkit.bak"
`, manager)
	if err := os.WriteFile(filepath.Join(root, ".dotkit", "config.yaml"), []byte(configYAML), 0o644); err != nil {
		t.Fatal(err)
	}

	app := newTestApp(t.TempDir(), "")
	var stdout, stderr strings.Builder
	app.Stdout = &stdout
	app.Stderr = &stderr
	done := make(chan int, 1)
	go func() {
		done <- app.Run([]string{
			"apply",
			"--root", root,
			"-f", filepath.Join(root, ".dotkit", "hosts", "test.yaml"),
			"--yes",
		})
	}()

	deadline := time.Now().Add(5 * time.Second)
	for {
		if _, err := os.Stat(marker); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("package install did not start")
		}
		time.Sleep(20 * time.Millisecond)
	}
	if err := syscall.Kill(os.Getpid(), syscall.SIGINT); err != nil {
		t.Fatal(err)
	}
	select {
	case code := <-done:
		if code != 130 {
			t.Fatalf("exit code = %d, want 130; stderr=%s", code, stderr.String())
		}
	case <-time.After(5 * time.Second):
		t.Fatal("dotkit did not stop after SIGINT")
	}
	if !strings.Contains(stderr.String(), "operation canceled") {
		t.Fatalf("cancellation message missing: %s", stderr.String())
	}
	if _, err := os.Stat(filepath.Join(root, ".dotkit", ".state", "lock")); !os.IsNotExist(err) {
		t.Fatalf("lock was not released after cancellation: %v", err)
	}

	code, retryOut, retryErr := runCLI(root, "", "apply", "-f", ".dotkit/hosts/test.yaml", "--dry-run")
	if code != 0 {
		t.Fatalf("retry failed after cancellation: %s", retryErr)
	}
	if !strings.Contains(retryOut, "Package install") {
		t.Fatalf("retry did not plan the interrupted package again:\n%s", retryOut)
	}
}
