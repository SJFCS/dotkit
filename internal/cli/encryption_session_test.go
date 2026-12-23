package cli

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"dotkit/internal/config"
	"dotkit/internal/state"
	"dotkit/internal/tui"
)

const testSessionToken = "session-token"

func TestAcquireEncryptionSessionUsesEnvironmentOnlyWhenUnconfigured(t *testing.T) {
	t.Setenv("BW_SESSION", "")
	ctx := context.Background()
	app := &App{Stdin: strings.NewReader(""), Stderr: io.Discard}
	cfg := &config.Config{Root: t.TempDir()}

	env, ran, err := app.acquireEncryptionSession(ctx, cfg, nil, -1)
	if err != nil {
		t.Fatal(err)
	}
	if env != nil || ran {
		t.Fatalf("unconfigured session = %#v, ran=%t", env, ran)
	}

	t.Setenv("BW_SESSION", "environment-token")
	env, ran, err = app.acquireEncryptionSession(ctx, cfg, nil, -1)
	if err != nil {
		t.Fatal(err)
	}
	if env["BW_SESSION"] != "environment-token" || ran {
		t.Fatalf("environment session = %#v, ran=%t", env, ran)
	}

	cfg.Encryption.Session = &config.EncryptionSessionSettings{
		Env:     "BW_SESSION",
		Command: config.RunTemplate{filepath.Join(t.TempDir(), "must-not-run")},
	}
	env, ran, err = app.acquireEncryptionSession(ctx, cfg, nil, -1)
	if err != nil {
		t.Fatal(err)
	}
	if env["BW_SESSION"] != "environment-token" || ran {
		t.Fatalf("configured session ignored environment = %#v, ran=%t", env, ran)
	}
}

func TestAcquireEncryptionSessionRunsCommandAndCapturesOutput(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell session command")
	}
	t.Setenv("BW_SESSION", "")
	root := t.TempDir()
	logPath := filepath.Join(t.TempDir(), "unlock.log")
	unlock := writeSessionUnlockScript(t, logPath)
	cfg := &config.Config{
		Root: root,
		Encryption: config.EncryptionSettings{
			Session: &config.EncryptionSessionSettings{
				Env:         "BW_SESSION",
				Interactive: true,
				Command:     config.RunTemplate{unlock, "unlock", "--raw"},
			},
		},
	}
	app := &App{Stdin: strings.NewReader(""), Stderr: io.Discard}

	env, ran, err := app.acquireEncryptionSession(context.Background(), cfg, nil, -1)
	if err != nil {
		t.Fatal(err)
	}
	if env["BW_SESSION"] != testSessionToken || !ran {
		t.Fatalf("direct session = %#v, ran=%t", env, ran)
	}

	interactiveItem := -1
	env, ran, err = app.acquireEncryptionSession(
		context.Background(),
		cfg,
		func(ctx context.Context, item int, command *exec.Cmd) error {
			interactiveItem = item
			return command.Run()
		},
		7,
	)
	if err != nil {
		t.Fatal(err)
	}
	if env["BW_SESSION"] != testSessionToken || !ran || interactiveItem != 7 {
		t.Fatalf("interactive session = %#v, ran=%t item=%d", env, ran, interactiveItem)
	}
	if got := strings.Count(string(mustRead(t, logPath)), "unlock --raw"); got != 2 {
		t.Fatalf("unlock invocations = %d, want 2", got)
	}
}

func TestAcquireEncryptionSessionSkipsInteractiveRunnerWhenDisabled(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell session command")
	}
	t.Setenv("BW_SESSION", "")
	root := t.TempDir()
	logPath := filepath.Join(t.TempDir(), "unlock.log")
	unlock := writeSessionUnlockScript(t, logPath)
	cfg := &config.Config{
		Root: root,
		Encryption: config.EncryptionSettings{
			Session: &config.EncryptionSessionSettings{
				Env:     "BW_SESSION",
				Command: config.RunTemplate{unlock, "unlock", "--raw"},
			},
		},
	}
	app := &App{Stdin: strings.NewReader(""), Stderr: io.Discard}
	called := false

	env, ran, err := app.acquireEncryptionSession(
		context.Background(),
		cfg,
		func(context.Context, int, *exec.Cmd) error {
			called = true
			return nil
		},
		7,
	)
	if err != nil {
		t.Fatal(err)
	}
	if called {
		t.Fatal("interactive runner was called with interactive disabled")
	}
	if env["BW_SESSION"] != testSessionToken || !ran {
		t.Fatalf("session = %#v, ran=%t", env, ran)
	}
	if got := strings.Count(string(mustRead(t, logPath)), "unlock --raw"); got != 1 {
		t.Fatalf("unlock invocations = %d, want 1", got)
	}
}

func TestApplyAcquiresSessionOnceForEncryptedPlan(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell encryption adapter")
	}
	t.Setenv("BW_SESSION", "")
	root := t.TempDir()
	unlockLog := filepath.Join(t.TempDir(), "unlock.log")
	cryptoLog := filepath.Join(t.TempDir(), "crypto.log")
	unlock := writeSessionUnlockScript(t, unlockLog)
	script := writeSessionEncryptionScript(t, cryptoLog)
	targetOne := filepath.Join(t.TempDir(), "one")
	targetTwo := filepath.Join(t.TempDir(), "two")
	appYAML := fmt.Sprintf(`- name: app
  config:
    - source: .configs/app/one
      encrypt: true
      targets:
        linux: %q
    - source: .configs/app/two
      encrypt: true
      targets:
        linux: %q
`, targetOne, targetTwo)
	root = createRepo(t, root, appYAML, "", script)
	appendSessionConfig(t, root, "BW_SESSION", []string{unlock, "unlock", "--raw"})
	writeTestFile(t, filepath.Join(root, ".configs", "app", "one"), "CIPHER:\none", 0o644)
	writeTestFile(t, filepath.Join(root, ".configs", "app", "two"), "CIPHER:\ntwo", 0o644)
	host := filepath.Join(root, ".dotkit", "hosts", "test.yaml")

	code, _, stderr := runCLI(root, "", "apply", "-f", host, "--yes")
	if code != 0 {
		t.Fatalf("apply failed: %s", stderr)
	}
	assertFileContent(t, targetOne, "one")
	assertFileContent(t, targetTwo, "two")
	if got := strings.Count(string(mustRead(t, unlockLog)), "unlock --raw"); got != 1 {
		t.Fatalf("unlock invocations = %d, want 1", got)
	}
	if got := strings.Count(string(mustRead(t, cryptoLog)), "decrypt "); got != 2 {
		t.Fatalf("decrypt invocations = %d, want 2", got)
	}

	code, _, stderr = runCLI(root, "", "apply", "-f", host, "--yes")
	if code != 0 {
		t.Fatalf("repeated apply failed: %s", stderr)
	}
	if got := strings.Count(string(mustRead(t, unlockLog)), "unlock --raw"); got != 1 {
		t.Fatalf("repeated apply unlocked again: %d", got)
	}
	if got := strings.Count(string(mustRead(t, cryptoLog)), "decrypt "); got != 2 {
		t.Fatalf("repeated apply decrypted again: %d", got)
	}
}

func TestApplySkipsAuthorizationWhenPlanHasNoEncryption(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell session command")
	}
	t.Setenv("BW_SESSION", "")
	root := t.TempDir()
	unlockLog := filepath.Join(t.TempDir(), "unlock.log")
	unlock := writeSessionUnlockScript(t, unlockLog)
	script := writeSessionEncryptionScript(t, filepath.Join(t.TempDir(), "crypto.log"))
	target := filepath.Join(t.TempDir(), "plain")
	appYAML := fmt.Sprintf(`- name: app
  config:
    - source: .configs/app/plain
      targets:
        linux: %q
`, target)
	root = createRepo(t, root, appYAML, "", script)
	appendSessionConfig(t, root, "BW_SESSION", []string{unlock, "unlock", "--raw"})
	writeTestFile(t, filepath.Join(root, ".configs", "app", "plain"), "plain", 0o644)

	code, _, stderr := runCLI(
		root,
		"",
		"apply",
		"-f",
		filepath.Join(root, ".dotkit", "hosts", "test.yaml"),
		"--yes",
	)
	if code != 0 {
		t.Fatalf("apply failed: %s", stderr)
	}
	assertFileContent(t, target, "plain")
	if _, err := os.Stat(unlockLog); !os.IsNotExist(err) {
		t.Fatalf("session command ran without encryption: %v", err)
	}
}

func TestUnconfiguredSessionUsesOnlyBWEnvironment(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell encryption adapter")
	}
	root := t.TempDir()
	script := writeSessionEncryptionScript(t, filepath.Join(t.TempDir(), "crypto.log"))
	appYAML := `- name: app
  config:
    - source: .configs/app/secret
      encrypt: true
      targets:
        linux: /tmp/session-secret
`
	root = createRepo(t, root, appYAML, "", script)
	source := filepath.Join(root, ".configs", "app", "secret")
	writeTestFile(t, source, "secret", 0o640)

	t.Setenv("BW_SESSION", testSessionToken)
	if code, _, stderr := runCLI(root, "", "encrypt", "--root", root); code != 0 {
		t.Fatalf("encrypt with BW_SESSION failed: %s", stderr)
	}
	assertFileContent(t, source, "CIPHER:\nsecret")

	t.Setenv("BW_SESSION", "")
	if code, _, _ := runCLI(root, "", "decrypt", "--root", root); code == 0 {
		t.Fatal("decrypt succeeded without BW_SESSION")
	}
	assertFileContent(t, source, "CIPHER:\nsecret")
}

func TestDashboardApplyDefersTemplateAuthorizationUntilExecution(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell encryption adapter")
	}
	root := t.TempDir()
	unlockLog := filepath.Join(t.TempDir(), "unlock.log")
	cryptoLog := filepath.Join(t.TempDir(), "crypto.log")
	unlock := writeSessionUnlockScript(t, unlockLog)
	script := writeSessionEncryptionScript(t, cryptoLog)
	target := filepath.Join(t.TempDir(), "generated")
	appYAML := fmt.Sprintf(`- name: app
  config:
    - source: .configs/app/generated.tmpl
      encrypt: true
      targets:
        linux: %q
`, target)
	root = createRepo(t, root, appYAML, "", script)
	appendSessionConfig(t, root, "BW_SESSION", []string{unlock, "unlock", "--raw"})
	source := filepath.Join(root, ".configs", "app", "generated.tmpl")
	writeTestFile(t, source, "CIPHER:\nHello {{ .AppName }}", 0o644)
	host := filepath.Join(root, ".dotkit", "hosts", "test.yaml")

	t.Setenv("BW_SESSION", testSessionToken)
	if code, _, stderr := runCLI(root, "", "apply", "-f", host, "--yes"); code != 0 {
		t.Fatalf("initial apply failed: %s", stderr)
	}
	assertFileContent(t, target, "Hello app")
	_ = os.Remove(unlockLog)
	_ = os.Remove(cryptoLog)

	t.Setenv("BW_SESSION", "")
	runner := newTestApp(root, "")
	cfg, err := config.Load(root)
	if err != nil {
		t.Fatal(err)
	}
	selection, err := runner.selectApplications(cfg, host)
	if err != nil {
		t.Fatal(err)
	}
	store, err := state.Open(cfg.StateDir())
	if err != nil {
		t.Fatal(err)
	}
	inventory, inspections, err := runner.buildApplyDashboardInventory(
		cfg,
		store,
		selection,
		nil,
		applyFlags{},
	)
	if err != nil {
		t.Fatal(err)
	}
	item := inventory.apps[0].Items[0]
	result := item.Check(context.Background())
	if result.Err != nil || result.State != tui.CheckPending {
		t.Fatalf("pre-execution template check = %#v", result)
	}
	if len(inspections.cryptoPendingRules()) != 1 {
		t.Fatalf("pending crypto rules = %#v", inspections.cryptoPendingRules())
	}
	if _, err := os.Stat(cryptoLog); !os.IsNotExist(err) {
		t.Fatalf("pre-execution check ran the encryption adapter: %v", err)
	}
	if _, err := os.Stat(unlockLog); !os.IsNotExist(err) {
		t.Fatalf("pre-execution check unlocked the session: %v", err)
	}

	api := &sessionTestDashboardAPI{}
	if err := runner.executeApplyDashboardTasks(
		context.Background(),
		cfg,
		store,
		selection,
		nil,
		applyFlags{},
		inventory,
		inspections,
		api,
	); err != nil {
		t.Fatalf("execute dashboard tasks: %v", err)
	}
	if len(api.interactive) != 1 {
		t.Fatalf("interactive authorization calls = %d, want 1", len(api.interactive))
	}
	if strings.Contains(api.interactive[0], testSessionToken) {
		t.Fatal("session token was passed in argv")
	}
	if got := strings.Count(string(mustRead(t, unlockLog)), "unlock --raw"); got != 1 {
		t.Fatalf("unlock invocations = %d, want 1", got)
	}
	if got := strings.Count(string(mustRead(t, cryptoLog)), "decrypt "); got != 1 {
		t.Fatalf("template verification decrypts = %d, want 1", got)
	}
	if states := api.states[0]; len(states) == 0 || states[len(states)-1] != tui.ItemReady {
		t.Fatalf("item states after synchronized template = %#v", states)
	}
	for _, line := range api.logs {
		if strings.Contains(line, testSessionToken) {
			t.Fatalf("session token appeared in UI log: %q", line)
		}
	}
}

func TestDashboardApplyDoesNotAuthorizePlainPlan(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell session command")
	}
	t.Setenv("BW_SESSION", "")
	root := t.TempDir()
	unlockLog := filepath.Join(t.TempDir(), "unlock.log")
	unlock := writeSessionUnlockScript(t, unlockLog)
	script := writeSessionEncryptionScript(t, filepath.Join(t.TempDir(), "crypto.log"))
	target := filepath.Join(t.TempDir(), "plain")
	appYAML := fmt.Sprintf(`- name: app
  config:
    - source: .configs/app/plain
      targets:
        linux: %q
`, target)
	root = createRepo(t, root, appYAML, "", script)
	appendSessionConfig(t, root, "BW_SESSION", []string{unlock, "unlock", "--raw"})
	writeTestFile(t, filepath.Join(root, ".configs", "app", "plain"), "plain", 0o644)
	host := filepath.Join(root, ".dotkit", "hosts", "test.yaml")

	runner := newTestApp(root, "")
	cfg, err := config.Load(root)
	if err != nil {
		t.Fatal(err)
	}
	selection, err := runner.selectApplications(cfg, host)
	if err != nil {
		t.Fatal(err)
	}
	store, err := state.Open(cfg.StateDir())
	if err != nil {
		t.Fatal(err)
	}
	inventory, inspections, err := runner.buildApplyDashboardInventory(
		cfg,
		store,
		selection,
		nil,
		applyFlags{},
	)
	if err != nil {
		t.Fatal(err)
	}
	for index := range inventory.apps[0].Items {
		item := &inventory.apps[0].Items[index]
		if item.Check != nil {
			if result := item.Check(context.Background()); result.Err != nil {
				t.Fatal(result.Err)
			}
		}
	}
	api := &sessionTestDashboardAPI{}
	if err := runner.executeApplyDashboardTasks(
		context.Background(),
		cfg,
		store,
		selection,
		nil,
		applyFlags{},
		inventory,
		inspections,
		api,
	); err != nil {
		t.Fatalf("execute dashboard tasks: %v", err)
	}
	if len(api.interactive) != 0 {
		t.Fatalf("plain plan authorized session: %#v", api.interactive)
	}
	assertFileContent(t, target, "plain")
}

type sessionTestDashboardAPI struct {
	interactive []string
	states      map[int][]tui.ItemState
	logs        []string
}

func (a *sessionTestDashboardAPI) Writer(int) io.Writer {
	return io.Discard
}

func (a *sessionTestDashboardAPI) Flush(int) {}

func (a *sessionTestDashboardAPI) Log(_ int, format string, args ...any) {
	a.logs = append(a.logs, fmt.Sprintf(format, args...))
}

func (a *sessionTestDashboardAPI) SetState(item int, itemState tui.ItemState) {
	if a.states == nil {
		a.states = make(map[int][]tui.ItemState)
	}
	a.states[item] = append(a.states[item], itemState)
}

func (a *sessionTestDashboardAPI) RunInteractive(
	_ context.Context,
	_ int,
	command *exec.Cmd,
) error {
	a.interactive = append(a.interactive, strings.Join(command.Args, " "))
	return command.Run()
}

func appendSessionConfig(t *testing.T, root, envName string, command []string) {
	t.Helper()
	path := filepath.Join(root, ".dotkit", "config.yaml")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var builder strings.Builder
	builder.Write(data)
	builder.WriteString("  session:\n")
	fmt.Fprintf(&builder, "    env: %s\n", envName)
	builder.WriteString("    interactive: true\n")
	builder.WriteString("    command:\n")
	for _, part := range command {
		fmt.Fprintf(&builder, "      - %q\n", part)
	}
	builder.WriteString("    timeout: 10s\n")
	if err := os.WriteFile(path, []byte(builder.String()), 0o644); err != nil {
		t.Fatal(err)
	}
}

func writeSessionUnlockScript(t *testing.T, logPath string) string {
	t.Helper()
	script := filepath.Join(t.TempDir(), "unlock.sh")
	data := fmt.Sprintf(`#!/bin/sh
set -eu
printf '%%s\n' "$*" >> %q
printf '%%s\n' %q
`, logPath, testSessionToken)
	writeTestFile(t, script, data, 0o755)
	return script
}

func writeSessionEncryptionScript(t *testing.T, logPath string) string {
	t.Helper()
	script := filepath.Join(t.TempDir(), "session-crypto.sh")
	data := fmt.Sprintf(`#!/bin/sh
set -eu
if [ "${BW_SESSION:-}" != %q ]; then
  echo "missing session" >&2
  exit 9
fi
printf '%%s %%s\n' "$1" "$2" >> %q
action="$1"
file="$2"
tmp="$file.tmp"
case "$action" in
  encrypt)
    { printf 'CIPHER:\n'; cat "$file"; } > "$tmp"
    mv "$tmp" "$file"
    ;;
  decrypt)
    tail -c +9 "$file" > "$tmp"
    mv "$tmp" "$file"
    ;;
  *)
    exit 3
    ;;
esac
`, testSessionToken, logPath)
	writeTestFile(t, script, data, 0o755)
	return script
}
