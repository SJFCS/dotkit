package crypto

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"

	"dotkit/internal/config"
	"dotkit/internal/state"
)

func TestExistingSessionUsesConfiguredEnvironment(t *testing.T) {
	t.Setenv("BW_SESSION", "")
	t.Setenv("CUSTOM_SESSION", "")
	if env := ExistingSession(config.EncryptionSettings{}); env != nil {
		t.Fatalf("empty environment produced session %#v", env)
	}

	t.Setenv("BW_SESSION", "environment-token")
	env := ExistingSession(config.EncryptionSettings{})
	if env["BW_SESSION"] != "environment-token" {
		t.Fatalf("default session = %#v", env)
	}

	settings := config.EncryptionSettings{
		Session: &config.EncryptionSessionSettings{Env: "CUSTOM_SESSION"},
	}
	if env := ExistingSession(settings); env != nil {
		t.Fatalf("configured env fell back to BW_SESSION: %#v", env)
	}
	t.Setenv("CUSTOM_SESSION", "custom-token")
	if env := ExistingSession(settings); env["CUSTOM_SESSION"] != "custom-token" {
		t.Fatalf("custom session = %#v", env)
	}
}

func TestSessionUnlockCommandReusesEnvironmentBeforeRunning(t *testing.T) {
	t.Setenv("BW_SESSION", "")
	settings := config.EncryptionSettings{
		Session: &config.EncryptionSessionSettings{
			Env:     "BW_SESSION",
			Command: config.RunTemplate{"bw", "unlock", "--raw"},
			Timeout: config.Duration{Duration: 45 * time.Second},
		},
	}
	unlock, err := SessionUnlockCommand(settings)
	if err != nil {
		t.Fatal(err)
	}
	if unlock == nil ||
		unlock.EnvName != "BW_SESSION" ||
		!reflect.DeepEqual(unlock.Argv, []string{"bw", "unlock", "--raw"}) ||
		unlock.Timeout != 45*time.Second {
		t.Fatalf("unlock = %#v", unlock)
	}

	t.Setenv("BW_SESSION", "existing-token")
	unlock, err = SessionUnlockCommand(settings)
	if err != nil {
		t.Fatal(err)
	}
	if unlock != nil {
		t.Fatalf("configured unlock ran despite existing session: %#v", unlock)
	}
}

func TestSessionUnlockCommandIsAbsentWithoutSessionSettings(t *testing.T) {
	t.Setenv("BW_SESSION", "")
	unlock, err := SessionUnlockCommand(config.EncryptionSettings{})
	if err != nil {
		t.Fatal(err)
	}
	if unlock != nil {
		t.Fatalf("unconfigured session produced unlock command: %#v", unlock)
	}
	unlock, err = SessionUnlockCommand(config.EncryptionSettings{
		Session: &config.EncryptionSessionSettings{Env: "BW_SESSION"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if unlock != nil {
		t.Fatalf("session without command produced unlock command: %#v", unlock)
	}
}

func TestSessionFromOutputTrimsNewlineAndRejectsEmpty(t *testing.T) {
	env, err := SessionFromOutput("BW_SESSION", []byte(" token-123 \r\n"))
	if err != nil {
		t.Fatal(err)
	}
	if env["BW_SESSION"] != "token-123" {
		t.Fatalf("session = %#v", env)
	}
	if _, err := SessionFromOutput("BW_SESSION", []byte("\n")); err == nil ||
		!strings.Contains(err.Error(), "returned no value") {
		t.Fatalf("empty output error = %v", err)
	}
}

func TestSessionEnvOverlayReplacesExistingValue(t *testing.T) {
	env := SessionEnv{"BW_SESSION": "new-token"}
	got := env.Overlay([]string{
		"PATH=/bin",
		"BW_SESSION=old-token",
		"HOME=/tmp/home",
	})
	want := []string{
		"PATH=/bin",
		"HOME=/tmp/home",
		"BW_SESSION=new-token",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("overlay = %#v, want %#v", got, want)
	}
}

func TestManagerInjectsSessionEnvironment(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell adapter")
	}
	dir := t.TempDir()
	store, err := state.Open(filepath.Join(dir, ".state"))
	if err != nil {
		t.Fatal(err)
	}
	script := filepath.Join(dir, "session-crypto.sh")
	data := `#!/bin/sh
set -eu
[ "${BW_SESSION:-}" = "session-token" ] || exit 9
tmp="$2.tmp"
{ printf 'CIPHER:\n'; cat "$2"; } > "$tmp"
mv "$tmp" "$2"
`
	if err := os.WriteFile(script, []byte(data), 0o755); err != nil {
		t.Fatal(err)
	}
	manager := &Manager{
		Settings: config.EncryptionSettings{
			MagicHeader: "CIPHER:",
			Run:         config.RunTemplate{script, "{action}", "{file}"},
		},
		State: store,
		Env:   SessionEnv{"BW_SESSION": "session-token"},
	}
	source := filepath.Join(dir, "plain")
	if err := os.WriteFile(source, []byte("secret"), 0o640); err != nil {
		t.Fatal(err)
	}
	cipher := filepath.Join(dir, "cipher")
	if err := manager.Encrypt(context.Background(), source, cipher); err != nil {
		t.Fatalf("encrypt with session environment: %v", err)
	}
	content, err := os.ReadFile(cipher)
	if err != nil {
		t.Fatal(err)
	}
	if string(content) != "CIPHER:\nsecret" {
		t.Fatalf("cipher = %q", content)
	}
}
