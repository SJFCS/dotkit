package deploy

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"dotkit/internal/planner"
)

func TestIsSatisfiedSymlinkDirectory(t *testing.T) {
	fixture := newFixture(t)
	sourceRoot := filepath.Join(fixture.cfg.DotfileDir(), ".configs", "app", "themes")
	writeFile(t, filepath.Join(sourceRoot, "omniwm-dark"), "dark", 0o644)
	writeFile(t, filepath.Join(sourceRoot, "nested", "omniwm-light"), "light", 0o640)
	targetRoot := filepath.Join(fixture.root, "themes")
	operation := fixture.operation("app", ".configs/app/themes", targetRoot, "symlink", false, "")

	if err := fixture.engine.DeployRule(context.Background(), operation); err != nil {
		t.Fatal(err)
	}
	satisfied, err := IsSatisfied(fixture.cfg, fixture.store, operation, fixture.engine.Facts)
	if err != nil {
		t.Fatal(err)
	}
	if !satisfied {
		t.Fatal("freshly deployed symlink directory is not satisfied")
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
		t.Fatal("replaced symlink is still reported as satisfied")
	}
}

func TestIsSatisfiedCopyTracksContentAndMode(t *testing.T) {
	fixture := newFixture(t)
	source := filepath.Join(fixture.cfg.DotfileDir(), ".configs", "app", "config")
	writeFile(t, source, "one", 0o644)
	target := filepath.Join(fixture.root, "config")
	operation := fixture.operation("app", ".configs/app/config", target, "copy", false, "")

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
	source := filepath.Join(fixture.cfg.DotfileDir(), ".configs", "app", "rendered")
	writeFile(t, source, "{{ .Metadata.value }}", 0o644)
	target := filepath.Join(fixture.root, "rendered")
	operation := fixture.operation("app", ".configs/app/rendered", target, "template", false, "")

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

func TestIsSatisfiedDirectoryHonorsExcludes(t *testing.T) {
	fixture := newFixture(t)
	sourceRoot := filepath.Join(fixture.cfg.DotfileDir(), ".configs", "app", "themes")
	writeFile(t, filepath.Join(sourceRoot, "public"), "public", 0o644)
	writeFile(t, filepath.Join(sourceRoot, "secret"), "secret", 0o600)
	targetRoot := filepath.Join(fixture.root, "themes")
	operation := fixture.operation("app", ".configs/app/themes", targetRoot, "copy", false, "")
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

func TestIsSatisfiedEncryptedCopyTracksSourceAndTarget(t *testing.T) {
	fixture := newFixture(t)
	source := filepath.Join(fixture.cfg.DotfileDir(), ".configs", "app", "secret")
	writeFile(t, source, "CIPHER:\nsecret", 0o751)
	target := filepath.Join(fixture.root, "secret")
	operation := fixture.operation("app", ".configs/app/secret", target, "copy", true, "")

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
