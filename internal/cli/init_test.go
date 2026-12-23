package cli

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"dotkit/internal/config"
)

func isolateCLIConfig(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Setenv("APPDATA", t.TempDir())
	} else {
		t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	}
}

func runRawApp(app *App, args ...string) (int, string, string) {
	var stdout, stderr bytes.Buffer
	app.Stdout = &stdout
	app.Stderr = &stderr
	code := app.Run(args)
	return code, stdout.String(), stderr.String()
}

func TestCommandsUseGlobalWorkdirInsteadOfCurrentDirectory(t *testing.T) {
	isolateCLIConfig(t)
	base := t.TempDir()
	globalRepo := createRepo(t, filepath.Join(base, "global"), "", "", "")
	overrideRepo := createRepo(t, filepath.Join(base, "override"), "", "", "")
	cwdRepo := createRepo(t, filepath.Join(base, "cwd"), "", "", "")
	actual := filepath.Join(base, "home", "tool.conf")
	writeTestFile(t, actual, "managed", 0o644)
	if err := config.WriteGlobal(globalRepo); err != nil {
		t.Fatal(err)
	}

	code, _, stderr := runRawApp(newTestApp(cwdRepo, ""), "add", "--name", "tool", actual)
	if code != 0 {
		t.Fatalf("add with global workdir failed: %s", stderr)
	}
	assertFileContent(t, filepath.Join(globalRepo, ".configs", "tool", "tool.conf"), "managed")
	if _, err := os.Stat(filepath.Join(cwdRepo, ".configs", "tool")); !os.IsNotExist(err) {
		t.Fatalf("command used cwd repository instead of global workdir: %v", err)
	}

	code, _, stderr = runRawApp(
		newTestApp(cwdRepo, ""),
		"add", "--root", overrideRepo, "--name", "tool", actual,
	)
	if code != 0 {
		t.Fatalf("add with --root failed: %s", stderr)
	}
	assertFileContent(t, filepath.Join(overrideRepo, ".configs", "tool", "tool.conf"), "managed")
}

func TestCommandsDefaultToHomeDotfileWhenGlobalConfigIsAbsent(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX home path")
	}
	isolateCLIConfig(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	root := createRepo(t, filepath.Join(home, ".dotfile"), "", "", "")
	cwdRepo := createRepo(t, filepath.Join(t.TempDir(), "cwd"), "", "", "")
	actual := filepath.Join(t.TempDir(), "tool.conf")
	writeTestFile(t, actual, "managed", 0o644)

	code, _, stderr := runRawApp(newTestApp(cwdRepo, ""), "add", "--name", "tool", actual)
	if code != 0 {
		t.Fatalf("add with default workdir failed: %s", stderr)
	}
	assertFileContent(t, filepath.Join(root, ".configs", "tool", "tool.conf"), "managed")
}

func TestInitRejectsExistingPlainDirectory(t *testing.T) {
	isolateCLIConfig(t)
	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, "existing"), "keep", 0o644)

	code, _, stderr := runRawApp(newTestApp(t.TempDir(), ""), "init", "--dir", root)
	if code == 0 || !strings.Contains(stderr, "already exists") {
		t.Fatalf("init code = %d, stderr = %s", code, stderr)
	}
	assertFileContent(t, filepath.Join(root, "existing"), "keep")
	if _, err := config.GlobalConfigPath(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(mustGlobalConfigPath(t)); !os.IsNotExist(err) {
		t.Fatalf("failed init wrote global config: %v", err)
	}
}

func TestInitPrintConfigHasNoSideEffects(t *testing.T) {
	isolateCLIConfig(t)
	root := filepath.Join(t.TempDir(), "dotfiles")

	code, stdout, stderr := runRawApp(newTestApp(t.TempDir(), ""), "init", "--print-config", "--dir", root)
	if code != 0 {
		t.Fatalf("init --print-config failed: %s", stderr)
	}
	if stdout != defaultConfigYAML {
		t.Fatalf("printed config differs from default config:\n%s", stdout)
	}
	if !strings.Contains(stdout, "installed:") {
		t.Fatalf("printed config has no package detection commands:\n%s", stdout)
	}
	if _, err := os.Stat(root); !os.IsNotExist(err) {
		t.Fatalf("--print-config created repository directory: %v", err)
	}
	if _, err := os.Stat(mustGlobalConfigPath(t)); !os.IsNotExist(err) {
		t.Fatalf("--print-config wrote global config: %v", err)
	}
}

func TestInitExistingNonDotkitGitRepository(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	for _, tc := range []struct {
		name       string
		answer     string
		wantConfig bool
	}{
		{name: "decline", answer: "n\n"},
		{name: "continue", answer: "y\nalice\ndarwin\nmacos\nmacbook\narm64\nalice-macbook\n", wantConfig: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			isolateCLIConfig(t)
			root := filepath.Join(t.TempDir(), "repo")
			if err := os.MkdirAll(root, 0o755); err != nil {
				t.Fatal(err)
			}
			writeTestFile(t, filepath.Join(root, "README.md"), "existing", 0o644)
			if err := runGit(root, "init"); err != nil {
				t.Fatal(err)
			}
			code, _, stderr := runRawApp(newTestApp(t.TempDir(), tc.answer), "init", "--dir", root)
			if code != 0 {
				t.Fatalf("init failed: %s", stderr)
			}
			_, statErr := os.Stat(filepath.Join(root, ".dotkit", "config.yaml"))
			if tc.wantConfig && statErr != nil {
				t.Fatalf("dotkit config not created: %v", statErr)
			}
			if !tc.wantConfig {
				if !os.IsNotExist(statErr) {
					t.Fatalf("declined init created config: %v", statErr)
				}
				if _, err := os.Stat(mustGlobalConfigPath(t)); !os.IsNotExist(err) {
					t.Fatalf("declined init wrote global config: %v", err)
				}
				return
			}
			global, err := config.LoadGlobal()
			if err != nil {
				t.Fatal(err)
			}
			if global.Workdir != root {
				t.Fatalf("workdir = %q, want %q", global.Workdir, root)
			}
			if global.Host != "alice-macbook" {
				t.Fatalf("host = %q, want alice-macbook", global.Host)
			}
			assertFileContent(t, filepath.Join(root, "README.md"), "existing")
		})
	}
}

func TestInitAlwaysWritesWorkdirForExistingDotkitRepository(t *testing.T) {
	isolateCLIConfig(t)
	root := createRepo(t, filepath.Join(t.TempDir(), "repo"), "", "", "")
	hostPath := filepath.Join(root, ".dotkit", "hosts", "test.yaml")
	hostBefore := string(mustRead(t, hostPath))

	code, _, stderr := runRawApp(newTestApp(t.TempDir(), "n\n"), "init", "--dir", root)
	if code != 0 {
		t.Fatalf("init failed: %s", stderr)
	}
	global, err := config.LoadGlobal()
	if err != nil {
		t.Fatal(err)
	}
	if global.Workdir != root {
		t.Fatalf("workdir = %q, want %q", global.Workdir, root)
	}
	if global.Host != "test" {
		t.Fatalf("host = %q, want test", global.Host)
	}
	assertFileContent(t, hostPath, hostBefore)
}

func TestInitDoesNotWriteWorkdirWhenMachineConfigPromptFails(t *testing.T) {
	isolateCLIConfig(t)
	root := createRepo(t, filepath.Join(t.TempDir(), "repo"), "", "", "")

	code, _, _ := runRawApp(newTestApp(t.TempDir(), ""), "init", "--dir", root)
	if code == 0 {
		t.Fatal("non-interactive init without confirmation succeeded")
	}
	if _, err := os.Stat(mustGlobalConfigPath(t)); !os.IsNotExist(err) {
		t.Fatalf("failed init wrote global config: %v", err)
	}
}

func TestInitCanWriteMachineConfigToExistingDotkitRepository(t *testing.T) {
	isolateCLIConfig(t)
	root := createRepo(t, filepath.Join(t.TempDir(), "repo"), "", "", "")
	input := "y\nalice\ndarwin\nmacos\nmacbook\narm64\nalice-macbook\n"

	code, _, stderr := runRawApp(newTestApp(t.TempDir(), input), "init", "--dir", root)
	if code != 0 {
		t.Fatalf("init failed: %s", stderr)
	}
	host := string(mustRead(t, filepath.Join(root, ".dotkit", "hosts", "alice-macbook.yaml")))
	if !strings.Contains(host, "name: \"alice-macbook\"") {
		t.Fatalf("machine config was not written:\n%s", host)
	}
}

func TestInitGitHubCloneWritesWorkdirOnlyAfterValidatingRepository(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	t.Setenv("GIT_AUTHOR_NAME", "dotkit-test")
	t.Setenv("GIT_AUTHOR_EMAIL", "dotkit@example.invalid")
	t.Setenv("GIT_COMMITTER_NAME", "dotkit-test")
	t.Setenv("GIT_COMMITTER_EMAIL", "dotkit@example.invalid")

	t.Run("missing dotkit config preserves workdir", func(t *testing.T) {
		isolateCLIConfig(t)
		source := filepath.Join(t.TempDir(), "source")
		writeTestFile(t, filepath.Join(source, "README.md"), "invalid", 0o644)
		initAndCommit(t, source)
		existing := createRepo(t, filepath.Join(t.TempDir(), "existing"), "", "", "")
		if err := config.WriteGlobal(existing); err != nil {
			t.Fatal(err)
		}
		target := filepath.Join(t.TempDir(), "clone")

		code, _, _ := runRawApp(
			newTestApp(t.TempDir(), ""),
			"init", "--dir", target, "--mode", "git", "--url", source,
		)
		if code == 0 {
			t.Fatal("clone without dotkit config succeeded")
		}
		if _, err := os.Stat(target); !os.IsNotExist(err) {
			t.Fatalf("failed clone left target behind: %v", err)
		}
		global, err := config.LoadGlobal()
		if err != nil {
			t.Fatal(err)
		}
		if global.Workdir != existing {
			t.Fatalf("failed clone changed workdir to %q", global.Workdir)
		}
	})

	t.Run("valid repository", func(t *testing.T) {
		isolateCLIConfig(t)
		source := createRepo(t, filepath.Join(t.TempDir(), "source"), "", "", "")
		initAndCommit(t, source)
		target := filepath.Join(t.TempDir(), "clone")

		code, _, stderr := runRawApp(
			newTestApp(t.TempDir(), "n\n"),
			"init", "--dir", target, "--mode", "git", "--url", source,
		)
		if code != 0 {
			t.Fatalf("clone init failed: %s", stderr)
		}
		if _, err := os.Stat(filepath.Join(target, ".git")); err != nil {
			t.Fatalf("cloned repository is missing .git: %v", err)
		}
		global, err := config.LoadGlobal()
		if err != nil {
			t.Fatal(err)
		}
		if global.Workdir != target {
			t.Fatalf("workdir = %q, want %q", global.Workdir, target)
		}
		if global.Host != "test" {
			t.Fatalf("host = %q, want test", global.Host)
		}
	})
}

func TestInitPromptsForLocalOrGitMode(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	t.Setenv("GIT_AUTHOR_NAME", "dotkit-test")
	t.Setenv("GIT_AUTHOR_EMAIL", "dotkit@example.invalid")
	t.Setenv("GIT_COMMITTER_NAME", "dotkit-test")
	t.Setenv("GIT_COMMITTER_EMAIL", "dotkit@example.invalid")
	isolateCLIConfig(t)
	source := createRepo(t, filepath.Join(t.TempDir(), "source"), "", "", "")
	initAndCommit(t, source)
	target := filepath.Join(t.TempDir(), "clone")
	input := "2\n" + source + "\nn\n"

	code, _, stderr := runRawApp(
		newTestApp(t.TempDir(), input),
		"init", "--dir", target,
	)
	if code != 0 {
		t.Fatalf("interactive git init failed: %s", stderr)
	}
	if _, err := os.Stat(filepath.Join(target, ".dotkit", "config.yaml")); err != nil {
		t.Fatalf("git mode did not clone repository: %v", err)
	}
	global, err := config.LoadGlobal()
	if err != nil {
		t.Fatal(err)
	}
	if global.Workdir != target {
		t.Fatalf("workdir = %q, want %q", global.Workdir, target)
	}
	if global.Host != "test" {
		t.Fatalf("host = %q, want test", global.Host)
	}
}

func TestInitRequiresTerminalForInteractiveSelection(t *testing.T) {
	isolateCLIConfig(t)
	root := filepath.Join(t.TempDir(), "repo")
	app := newTestApp(t.TempDir(), "")
	app.prompter = nil

	code, _, stderr := runRawApp(app, "init", "--dir", root)
	if code == 0 || !strings.Contains(stderr, "not an interactive terminal") {
		t.Fatalf("init code = %d, stderr = %s", code, stderr)
	}
	if _, err := os.Stat(root); !os.IsNotExist(err) {
		t.Fatalf("non-interactive init created target: %v", err)
	}
	if _, err := os.Stat(mustGlobalConfigPath(t)); !os.IsNotExist(err) {
		t.Fatalf("non-interactive init wrote global config: %v", err)
	}
}

func TestCobraHelpAndShellCompletion(t *testing.T) {
	code, stdout, stderr := runRawApp(newTestApp(t.TempDir(), ""), "--help")
	if code != 0 {
		t.Fatalf("help failed: %s", stderr)
	}
	for _, expected := range []string{"Initialization:", "Configuration:", "Encryption:", "Apply & Unapply:", "init", "completion", "Show command help"} {
		if !strings.Contains(stdout, expected) {
			t.Fatalf("help output missing %q:\n%s", expected, stdout)
		}
	}

	code, stdout, stderr = runRawApp(newTestApp(t.TempDir(), ""), "init", "--help")
	if code != 0 {
		t.Fatalf("init help failed: %s", stderr)
	}
	for _, expected := range []string{"--mode", "--url", "--branch", "Show help"} {
		if !strings.Contains(stdout, expected) {
			t.Fatalf("init help output missing %q:\n%s", expected, stdout)
		}
	}

	code, stdout, stderr = runRawApp(newTestApp(t.TempDir(), ""), "completion", "zsh")
	if code != 0 {
		t.Fatalf("completion failed: %s", stderr)
	}
	if !strings.Contains(stdout, "#compdef dotkit") {
		t.Fatalf("unexpected zsh completion:\n%s", stdout[:min(len(stdout), 300)])
	}
}

func TestCobraHelpUsesFixedGroupAndCommandOrder(t *testing.T) {
	code, stdout, stderr := runRawApp(newTestApp(t.TempDir(), ""), "--help")
	if code != 0 {
		t.Fatalf("help failed: %s", stderr)
	}
	type entry struct {
		group   string
		command string
	}
	var got []entry
	currentGroup := ""
	for _, line := range strings.Split(stdout, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		if !strings.HasPrefix(line, " ") && strings.HasSuffix(trimmed, ":") {
			currentGroup = trimmed
			if currentGroup == "Usage:" || currentGroup == "Flags:" || currentGroup == "Global Flags:" {
				currentGroup = ""
			}
			continue
		}
		if currentGroup == "" || !strings.HasPrefix(line, "  ") {
			continue
		}
		fields := strings.Fields(trimmed)
		if len(fields) > 0 {
			got = append(got, entry{group: currentGroup, command: fields[0]})
		}
	}
	want := []entry{
		{"Initialization:", "init"},
		{"Configuration:", "add"},
		{"Configuration:", "edit"},
		{"Configuration:", "list-file"},
		{"Configuration:", "vim-wrapper"},
		{"Encryption:", "encrypt"},
		{"Encryption:", "decrypt"},
		{"Apply & Unapply:", "apply"},
		{"Apply & Unapply:", "unapply"},
		{"Other:", "help"},
		{"Other:", "completion"},
	}
	if len(got) != len(want) {
		t.Fatalf("help entries = %#v, want %#v\n%s", got, want, stdout)
	}
	for index := range want {
		if got[index] != want[index] {
			t.Fatalf("help entry %d = %#v, want %#v\n%s", index, got[index], want[index], stdout)
		}
	}
}

func initAndCommit(t *testing.T, root string) {
	t.Helper()
	if err := runGit(root, "init"); err != nil {
		t.Fatal(err)
	}
	if err := runGit(root, "add", "-A"); err != nil {
		t.Fatal(err)
	}
	if err := runGit(root, "-c", "commit.gpgsign=false", "commit", "-m", "initial"); err != nil {
		t.Fatal(err)
	}
}

func mustGlobalConfigPath(t *testing.T) string {
	t.Helper()
	path, err := config.GlobalConfigPath()
	if err != nil {
		t.Fatal(err)
	}
	return path
}
