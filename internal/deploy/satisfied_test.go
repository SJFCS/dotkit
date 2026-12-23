package deploy

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"dotkit/internal/config"
	"dotkit/internal/crypto"
	"dotkit/internal/planner"
)

func TestIsSatisfiedRegularDirectory(t *testing.T) {
	fixture := newFixture(t)
	sourceRoot := filepath.Join(fixture.cfg.DotfileDir(), ".configs", "app", "themes")
	writeFile(t, filepath.Join(sourceRoot, "omniwm-dark"), "dark", 0o644)
	writeFile(t, filepath.Join(sourceRoot, "nested", "omniwm-light"), "light", 0o640)
	targetRoot := filepath.Join(fixture.root, "themes")
	operation := fixture.operation("app", ".configs/app/themes", targetRoot, false, "")

	if err := fixture.engine.DeployRule(context.Background(), operation); err != nil {
		t.Fatal(err)
	}
	satisfied, err := IsSatisfied(fixture.cfg, fixture.store, operation, fixture.engine.Facts)
	if err != nil {
		t.Fatal(err)
	}
	if !satisfied {
		t.Fatal("freshly deployed directory is not satisfied")
	}

	writeFile(t, filepath.Join(targetRoot, "unmanaged"), "keep", 0o644)
	satisfied, err = IsSatisfied(fixture.cfg, fixture.store, operation, fixture.engine.Facts)
	if err != nil {
		t.Fatal(err)
	}
	if !satisfied {
		t.Fatal("unmanaged file in shared directory changed satisfaction")
	}

	if err := os.Remove(filepath.Join(targetRoot, "omniwm-dark")); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(targetRoot, "omniwm-dark"), "replacement", 0o644)
	satisfied, err = IsSatisfied(fixture.cfg, fixture.store, operation, fixture.engine.Facts)
	if err != nil {
		t.Fatal(err)
	}
	if satisfied {
		t.Fatal("replaced file is still reported as satisfied")
	}
}

func TestIsSatisfiedCopyTracksContentAndMode(t *testing.T) {
	fixture := newFixture(t)
	source := filepath.Join(fixture.cfg.DotfileDir(), ".configs", "app", "config")
	writeFile(t, source, "one", 0o644)
	target := filepath.Join(fixture.root, "config")
	operation := fixture.operation("app", ".configs/app/config", target, false, "")

	if err := fixture.engine.DeployRule(context.Background(), operation); err != nil {
		t.Fatal(err)
	}
	assertSatisfied(t, fixture, operation, true)

	writeFile(t, source, "two", 0o644)
	assertSatisfied(t, fixture, operation, false)
	if err := fixture.engine.DeployRule(context.Background(), operation); err != nil {
		t.Fatal(err)
	}
	assertSatisfied(t, fixture, operation, true)

	if err := os.Chmod(target, 0o600); err != nil {
		t.Fatal(err)
	}
	assertSatisfied(t, fixture, operation, false)
}

func TestIsSatisfiedTemplateTracksMetadata(t *testing.T) {
	fixture := newFixture(t)
	writeAppYAML(t, fixture.cfg, "app", `- name: app
  metadata:
    value: hello
`)
	source := filepath.Join(fixture.cfg.DotfileDir(), ".configs", "app", "rendered.tmpl")
	writeFile(t, source, "{{ .Metadata.value }}", 0o644)
	target := filepath.Join(fixture.root, "rendered")
	operation := fixture.operation("app", ".configs/app/rendered.tmpl", target, false, "")

	if err := fixture.engine.DeployRule(context.Background(), operation); err != nil {
		t.Fatal(err)
	}
	assertContent(t, target, "hello")
	assertSatisfied(t, fixture, operation, true)

	writeAppYAML(t, fixture.cfg, "app", `- name: app
  metadata:
    value: world
`)
	assertSatisfied(t, fixture, operation, false)
	if err := fixture.engine.DeployRule(context.Background(), operation); err != nil {
		t.Fatal(err)
	}
	assertContent(t, target, "world")
	assertSatisfied(t, fixture, operation, true)
}

func TestIsSatisfiedEncryptedTemplateTracksRenderedContent(t *testing.T) {
	if testing.Short() {
		t.Skip("runs encryption helper script")
	}
	fixture := newFixture(t)
	writeAppYAML(t, fixture.cfg, "app", `- name: app
  metadata:
    value: hello
`)
	source := filepath.Join(fixture.cfg.DotfileDir(), ".configs", "app", "rendered.tmpl")
	writeFile(t, source, "CIPHER:\n{{ .Metadata.value }}", 0o640)
	target := filepath.Join(fixture.root, "rendered")
	operation := fixture.operation("app", ".configs/app/rendered.tmpl", target, true, "")

	if err := fixture.engine.DeployRule(context.Background(), operation); err != nil {
		t.Fatal(err)
	}
	pending, err := InspectSatisfaction(
		context.Background(),
		fixture.cfg,
		fixture.store,
		operation,
		fixture.engine.Facts,
		nil,
	)
	if err != nil {
		t.Fatal(err)
	}
	if pending.Satisfied || !pending.NeedsDecryption {
		t.Fatalf("satisfaction without session = %#v, want pending decryption", pending)
	}
	assertContent(t, target, "hello")
	assertSatisfied(t, fixture, operation, true)

	writeAppYAML(t, fixture.cfg, "app", `- name: app
  metadata:
    value: world
`)
	assertSatisfied(t, fixture, operation, false)
}

func TestInspectSatisfactionEncryptedTemplateUsesPrivateTempDirectory(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX encryption script")
	}
	fixture := newFixture(t)
	writeAppYAML(t, fixture.cfg, "app", `- name: app
  metadata:
    value: hello
`)
	source := filepath.Join(fixture.cfg.DotfileDir(), ".configs", "app", "rendered.tmpl")
	writeFile(t, source, "CIPHER:\nhello", 0o640)
	target := filepath.Join(fixture.root, "rendered")
	operation := fixture.operation("app", ".configs/app/rendered.tmpl", target, true, "")

	if err := fixture.engine.DeployRule(context.Background(), operation); err != nil {
		t.Fatal(err)
	}
	logPath := filepath.Join(t.TempDir(), "decrypt-paths.log")
	script := writeRecordingEncryptionScript(t, logPath)
	manager := &crypto.Manager{
		Settings: fixture.cfg.Encryption,
		Root:     fixture.cfg.Root,
	}
	manager.Settings.Run = config.RunTemplate{script, "{action}", "{file}"}

	result, err := InspectSatisfaction(
		context.Background(),
		fixture.cfg,
		fixture.store,
		operation,
		fixture.engine.Facts,
		manager,
	)
	if err != nil {
		t.Fatal(err)
	}
	if !result.Satisfied {
		t.Fatalf("satisfaction = %#v, want satisfied", result)
	}
	logged, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	path := strings.TrimSpace(string(logged))
	if path == "" {
		t.Fatal("encryption script did not record a temporary path")
	}
	tempDir := filepath.Dir(path)
	if filepath.Clean(tempDir) == filepath.Clean(os.TempDir()) {
		t.Fatalf("plaintext temporary file was placed directly in %s", tempDir)
	}
	if _, err := os.Stat(tempDir); !os.IsNotExist(err) {
		t.Fatalf("private temporary directory remains after inspection: %v", err)
	}
}

func TestIsSatisfiedDirectoryHonorsExcludes(t *testing.T) {
	fixture := newFixture(t)
	sourceRoot := filepath.Join(fixture.cfg.DotfileDir(), ".configs", "app", "themes")
	writeFile(t, filepath.Join(sourceRoot, "public"), "public", 0o644)
	writeFile(t, filepath.Join(sourceRoot, "secret"), "secret", 0o600)
	targetRoot := filepath.Join(fixture.root, "themes")
	operation := fixture.operation("app", ".configs/app/themes", targetRoot, false, "")
	operation.Excludes = []string{"secret"}

	if err := fixture.engine.DeployRule(context.Background(), operation); err != nil {
		t.Fatal(err)
	}
	assertSatisfied(t, fixture, operation, true)
	if _, err := os.Stat(filepath.Join(targetRoot, "secret")); !os.IsNotExist(err) {
		t.Fatalf("excluded file was deployed: %v", err)
	}
	writeFile(t, filepath.Join(targetRoot, "secret"), "manual", 0o600)
	assertSatisfied(t, fixture, operation, true)

	writeFile(t, filepath.Join(sourceRoot, "public"), "changed", 0o644)
	assertSatisfied(t, fixture, operation, false)
}

func writeRecordingEncryptionScript(t *testing.T, logPath string) string {
	t.Helper()
	script := filepath.Join(t.TempDir(), "recording-crypto.sh")
	data := fmt.Sprintf(`#!/bin/sh
set -eu
action="$1"
file="$2"
tmp="$file.tmp"
printf '%%s\n' "$file" >> %q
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
`, logPath)
	if err := os.WriteFile(script, []byte(data), 0o755); err != nil {
		t.Fatal(err)
	}
	return script
}

func TestIsSatisfiedEncryptedCopyTracksSourceAndTarget(t *testing.T) {
	fixture := newFixture(t)
	source := filepath.Join(fixture.cfg.DotfileDir(), ".configs", "app", "secret")
	writeFile(t, source, "CIPHER:\nsecret", 0o751)
	target := filepath.Join(fixture.root, "secret")
	operation := fixture.operation("app", ".configs/app/secret", target, true, "")

	if err := fixture.engine.DeployRule(context.Background(), operation); err != nil {
		t.Fatal(err)
	}
	assertContent(t, target, "secret")
	assertSatisfied(t, fixture, operation, true)

	writeFile(t, source, "CIPHER:\nchanged", 0o751)
	assertSatisfied(t, fixture, operation, false)
	if err := fixture.engine.DeployRule(context.Background(), operation); err != nil {
		t.Fatal(err)
	}
	assertSatisfied(t, fixture, operation, true)

	writeFile(t, target, "user-edit", 0o751)
	assertSatisfied(t, fixture, operation, false)
}

func assertSatisfied(t *testing.T, fixture *fixture, operation planner.Operation, want bool) {
	t.Helper()
	satisfied, err := IsSatisfied(fixture.cfg, fixture.store, operation, fixture.engine.Facts)
	if err != nil {
		t.Fatal(err)
	}
	if satisfied != want {
		t.Fatalf("IsSatisfied = %t, want %t", satisfied, want)
	}
}
