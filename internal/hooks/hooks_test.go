package hooks

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"dotkit/internal/config"
)

func TestRunnerUsesShellWorkingDirectoryAndEnv(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell hook test")
	}
	root := t.TempDir()
	work := filepath.Join(root, "work")
	if err := os.MkdirAll(work, 0o755); err != nil {
		t.Fatal(err)
	}
	var stdout bytes.Buffer
	runner := Runner{
		Root: root,
		Defaults: config.HookDefaults{
			Timeout: config.Duration{Duration: 2 * time.Second},
		},
		Stdout: &stdout,
		Stderr: &stdout,
	}
	err := runner.Run(context.Background(), config.Hook{
		Run:        `printf '%s:%s' "$DOTKIT_HOOK_TEST" "$PWD"`,
		WorkingDir: work,
		Env:        map[string]string{"DOTKIT_HOOK_TEST": "ok"},
	})
	if err != nil {
		t.Fatal(err)
	}
	got := stdout.String()
	if !strings.HasPrefix(got, "ok:") || !strings.HasSuffix(got, filepath.Clean(work)) {
		t.Fatalf("hook output = %q", got)
	}
}

func TestRunnerResolvesRepoRelativeScriptWithWorkingDirectory(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell hook test")
	}
	root := t.TempDir()
	work := filepath.Join(root, "work")
	if err := os.MkdirAll(work, 0o755); err != nil {
		t.Fatal(err)
	}
	script := filepath.Join(root, ".dotkit", "hooks", "demo.sh")
	if err := os.MkdirAll(filepath.Dir(script), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(
		script,
		[]byte("#!/bin/sh\nprintf '%s:%s' \"$DOTKIT_HOOK_TEST\" \"$PWD\"\n"),
		0o755,
	); err != nil {
		t.Fatal(err)
	}
	var stdout bytes.Buffer
	runner := Runner{
		Root: root,
		Defaults: config.HookDefaults{
			Timeout: config.Duration{Duration: 2 * time.Second},
		},
		Stdout: &stdout,
		Stderr: &stdout,
	}
	err := runner.Run(context.Background(), config.Hook{
		Run:        "./.dotkit/hooks/demo.sh",
		WorkingDir: work,
		Env:        map[string]string{"DOTKIT_HOOK_TEST": "ok"},
	})
	if err != nil {
		t.Fatal(err)
	}
	got := stdout.String()
	if !strings.HasPrefix(got, "ok:") || !strings.HasSuffix(got, filepath.Clean(work)) {
		t.Fatalf("hook output = %q", got)
	}
}

func TestRunnerHonorsTimeout(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell hook test")
	}
	runner := Runner{
		Root: t.TempDir(),
		Defaults: config.HookDefaults{
			Timeout: config.Duration{Duration: 50 * time.Millisecond},
		},
	}
	err := runner.Run(context.Background(), config.Hook{Run: "sleep 2"})
	if err == nil || !strings.Contains(err.Error(), "timed out") {
		t.Fatalf("Run error = %v, want timeout", err)
	}
}
