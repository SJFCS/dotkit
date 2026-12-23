package cli

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestVimWrapperPutsHostFileListAtTop(t *testing.T) {
	root := t.TempDir()
	targetRoot := filepath.Join(t.TempDir(), "target's dir")
	alphaTarget := filepath.Join(targetRoot, "alpha file")
	betaTarget := filepath.Join(targetRoot, "beta.conf")
	appYAML := fmt.Sprintf(`- name: alpha
  config:
    - source: .configs/alpha/file
      targets:
        linux: %q
- name: beta
  config:
    - source: .configs/beta/file
      targets:
        linux: %q
`, alphaTarget, betaTarget)
	root = createRepo(t, root, appYAML, "", "")
	writeTestFile(t, filepath.Join(root, ".configs", "alpha", "file"), "alpha", 0o644)
	writeTestFile(t, filepath.Join(root, ".configs", "beta", "file"), "beta", 0o644)
	hostA := filepath.Join(root, ".dotkit", "hosts", "host-a.yaml")
	hostB := filepath.Join(root, ".dotkit", "hosts", "host-b.yaml")
	writeTestFile(t, hostA, `- name: host-a
  applications:
    include: [alpha]
`, 0o644)
	writeTestFile(t, hostB, `- name: host-b
  applications:
    include: [alpha, beta]
`, 0o644)

	code, stdout, stderr := runRawApp(
		newTestApp(root, ""),
		"vim-wrapper",
		"--root", root,
		"-f", hostA,
		"-f", hostB,
	)
	if code != 0 {
		t.Fatalf("vim-wrapper failed: %s", stderr)
	}
	wantList := "dotkit_host_files=(\n  " +
		shellQuoteWord(hostA) + "\n  " +
		shellQuoteWord(hostB) + "\n)"
	for _, expected := range []string{
		"dotkit_root=" + shellQuoteWord(root),
		wantList,
		"vim() {",
		`args=(--root "$dotkit_root")`,
		`args+=(-f "$host")`,
		`dotkit list-file "${args[@]}"`,
		`index=${managed[(Ie)$target]}`,
		`dotkit edit "${managed[$index]}"`,
		`command vim "$@"`,
	} {
		if !strings.Contains(stdout, expected) {
			t.Fatalf("wrapper output missing %q:\n%s", expected, stdout)
		}
	}
	if strings.Index(stdout, wantList) > strings.Index(stdout, "vim() {") {
		t.Fatalf("host file list is not before vim function:\n%s", stdout)
	}
	for _, forbidden := range []string{"dotkit_managed_files", alphaTarget, betaTarget} {
		if strings.Contains(stdout, forbidden) {
			t.Fatalf("wrapper unexpectedly contains %q:\n%s", forbidden, stdout)
		}
	}
}

func TestVimWrapperInteractivelySelectsHostFiles(t *testing.T) {
	root := t.TempDir()
	targetRoot := t.TempDir()
	alphaTarget := filepath.Join(targetRoot, "alpha", "alpha.conf")
	betaTarget := filepath.Join(targetRoot, "beta", "beta.conf")
	appYAML := fmt.Sprintf(`- name: alpha
  config:
    - source: .configs/alpha/file
      targets:
        linux: %q
- name: beta
  config:
    - source: .configs/beta/file
      targets:
        linux: %q
`, alphaTarget, betaTarget)
	root = createRepo(t, root, appYAML, "", "")
	writeTestFile(t, filepath.Join(root, ".configs", "alpha", "file"), "alpha", 0o644)
	writeTestFile(t, filepath.Join(root, ".configs", "beta", "file"), "beta", 0o644)
	if err := os.Remove(filepath.Join(root, ".dotkit", "hosts", "test.yaml")); err != nil {
		t.Fatal(err)
	}
	hostA := filepath.Join(root, ".dotkit", "hosts", "host-a.yaml")
	hostB := filepath.Join(root, ".dotkit", "hosts", "host-b.yaml")
	writeTestFile(t, hostA, `- name: host-a
  applications:
    include: [alpha]
`, 0o644)
	writeTestFile(t, hostB, `- name: host-b
  applications:
    include: [beta]
`, 0o644)

	code, stdout, stderr := runRawApp(
		newTestApp(root, "1\n"),
		"vim-wrapper",
		"--root", root,
	)
	if code != 0 {
		t.Fatalf("vim-wrapper failed: %s", stderr)
	}
	if !strings.Contains(stdout, "  "+shellQuoteWord(hostA)+"\n") {
		t.Fatalf("selected host file missing from wrapper:\n%s", stdout)
	}
	for _, forbidden := range []string{hostB, alphaTarget, betaTarget} {
		if strings.Contains(stdout, forbidden) {
			t.Fatalf("unexpected %q appeared in wrapper:\n%s", forbidden, stdout)
		}
	}
}

func TestVimWrapperRequiresAllWhenNonInteractive(t *testing.T) {
	root := t.TempDir()
	targetRoot := t.TempDir()
	alphaTarget := filepath.Join(targetRoot, "alpha.conf")
	betaTarget := filepath.Join(targetRoot, "beta.conf")
	appYAML := fmt.Sprintf(`- name: alpha
  config:
    - source: .configs/alpha/file
      targets:
        linux: %q
- name: beta
  config:
    - source: .configs/beta/file
      targets:
        linux: %q
`, alphaTarget, betaTarget)
	root = createRepo(t, root, appYAML, "", "")
	writeTestFile(t, filepath.Join(root, ".configs", "alpha", "file"), "alpha", 0o644)
	writeTestFile(t, filepath.Join(root, ".configs", "beta", "file"), "beta", 0o644)
	if err := os.Remove(filepath.Join(root, ".dotkit", "hosts", "test.yaml")); err != nil {
		t.Fatal(err)
	}
	hostA := filepath.Join(root, ".dotkit", "hosts", "host-a.yaml")
	hostB := filepath.Join(root, ".dotkit", "hosts", "host-b.yaml")
	writeTestFile(t, hostA, `- name: host-a
  applications:
    include: [alpha]
`, 0o644)
	writeTestFile(t, hostB, `- name: host-b
  applications:
    include: [beta]
`, 0o644)

	nonInteractive := newTestApp(root, "")
	nonInteractive.prompter = nil
	code, _, stderr := runRawApp(nonInteractive, "vim-wrapper", "--root", root)
	if code == 0 || !strings.Contains(stderr, "--all") || !strings.Contains(stderr, "-f") {
		t.Fatalf("non-interactive wrapper code = %d, stderr = %s", code, stderr)
	}

	code, stdout, stderr := runRawApp(
		nonInteractive,
		"vim-wrapper",
		"--root", root,
		"--all",
	)
	if code != 0 {
		t.Fatalf("vim-wrapper --all failed: %s", stderr)
	}
	for _, host := range []string{hostA, hostB} {
		if !strings.Contains(stdout, shellQuoteWord(host)) {
			t.Fatalf("--all output missing host file %s:\n%s", host, stdout)
		}
	}
	for _, target := range []string{alphaTarget, betaTarget} {
		if strings.Contains(stdout, target) {
			t.Fatalf("--all output unexpectedly contains managed target %s:\n%s", target, stdout)
		}
	}
}

func TestVimWrapperRoutesManagedFilesThroughDotkitEdit(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell test")
	}
	zsh, err := exec.LookPath("zsh")
	if err != nil {
		t.Skip("zsh is not installed")
	}
	base := t.TempDir()
	fakeBin := filepath.Join(base, "bin")
	target := filepath.Join(base, "managed target.conf")
	other := filepath.Join(base, "other.conf")
	log := filepath.Join(base, "calls.log")
	root := t.TempDir()
	appYAML := fmt.Sprintf(`- name: app
  config:
    - source: .configs/app/file
      targets:
        linux: %q
`, target)
	root = createRepo(t, root, appYAML, "", "")
	writeTestFile(t, filepath.Join(root, ".configs", "app", "file"), "managed", 0o644)
	writeTestFile(t, other, "other", 0o644)
	writeTestFile(t, filepath.Join(fakeBin, "dotkit"), `#!/bin/sh
case "$1" in
  list-file)
    if [ "$2" != "--root" ] || [ "$3" != "$FAKE_ROOT" ] ||
      [ "$4" != "-f" ] || [ "$5" != "$FAKE_HOST_FILE" ]; then
      printf 'unexpected list-file arguments: %s\n' "$*" >&2
      exit 2
    fi
    printf '%s\n' "$FAKE_TARGET"
    ;;
  edit)
    printf 'edit:%s\n' "$2" >> "$FAKE_LOG"
    ;;
  *)
    exit 1
    ;;
esac
`, 0o755)
	writeTestFile(t, filepath.Join(fakeBin, "vim"), `#!/bin/sh
printf 'vim:%s\n' "$*" >> "$FAKE_LOG"
`, 0o755)
	_, wrapper, stderr := runRawApp(
		newTestApp(root, ""),
		"vim-wrapper",
		"--root", root,
	)
	if stderr != "" {
		t.Fatalf("vim-wrapper wrote stderr: %s", stderr)
	}
	script := filepath.Join(base, "run.zsh")
	writeTestFile(t, script, `eval "$DOTKIT_VIM_WRAPPER"
vim "$FAKE_TARGET"
vim "$FAKE_OTHER"
vim "$FAKE_TARGET" "$FAKE_OTHER"
cd "$(dirname "$FAKE_TARGET")"
vim "$(basename "$FAKE_TARGET")"
`, 0o644)
	command := exec.Command(zsh, "-f", script)
	command.Env = append(
		os.Environ(),
		"PATH="+fakeBin+string(os.PathListSeparator)+os.Getenv("PATH"),
		"DOTKIT_VIM_WRAPPER="+wrapper,
		"FAKE_TARGET="+target,
		"FAKE_OTHER="+other,
		"FAKE_ROOT="+root,
		"FAKE_HOST_FILE="+filepath.Join(root, ".dotkit", "hosts", "test.yaml"),
		"FAKE_LOG="+log,
	)
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("zsh wrapper run failed: %v\n%s", err, output)
	}
	want := strings.Join([]string{
		"edit:" + target,
		"vim:" + other,
		"vim:" + target + " " + other,
		"edit:" + target,
	}, "\n") + "\n"
	if got := string(mustRead(t, log)); got != want {
		t.Fatalf("wrapper calls:\n%s\nwant:\n%s", got, want)
	}
}
