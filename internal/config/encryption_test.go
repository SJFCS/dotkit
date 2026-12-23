package config

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestRegisteredEncryptionFilesScansEncryptedRulesAndExcludes(t *testing.T) {
	root := t.TempDir()
	writeEncryptionConfig(t, root, map[string]string{
		"first.yaml": `- name: first
  config:
    - source: .configs/shared
      encrypt: true
      exclude:
        - plain
        - private
      targets:
        linux: /tmp/first
`,
		"second.yaml": `- name: second
  config:
    - source: .configs/shared/secret.tmpl
      encrypt: true
      targets:
        linux: /tmp/second
`,
	})
	for _, name := range []string{"secret.tmpl", "plain", "other", "private/nested"} {
		writeEncryptionTestFile(t, filepath.Join(root, ".configs", "shared", name), "value")
	}
	cfg, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	files, err := RegisteredEncryptionFiles(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 2 {
		t.Fatalf("registered files = %#v", files)
	}
	if filepath.Base(files[0].Path) != "other" ||
		!reflect.DeepEqual(files[0].Applications, []string{"first"}) {
		t.Fatalf("first registered file = %#v", files[0])
	}
	if filepath.Base(files[1].Path) != "secret.tmpl" ||
		!reflect.DeepEqual(files[1].Applications, []string{"first", "second"}) {
		t.Fatalf("second registered file = %#v", files[1])
	}
}

func TestEnsureEncryptionRuleSplitsDirectoryRule(t *testing.T) {
	root := t.TempDir()
	writeEncryptionConfig(t, root, map[string]string{
		"app.yaml": `# keep application comment
- name: app
  config:
    - source: .configs/app/themes
      permissions: "0751"
      exclude:
        - existing
      targets:
        darwin: ~/Library/Application Support/ghostty/themes
        linux: ~/.config/ghostty/themes
`,
	})
	writeEncryptionTestFile(t, filepath.Join(root, ".configs", "app", "themes", "existing"), "existing")
	secret := filepath.Join(root, ".configs", "app", "themes", "secret")
	writeEncryptionTestFile(t, secret, "secret")
	cfg, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	updated, err := EnsureEncryptionRule(cfg, secret)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(updated, []string{"app"}) {
		t.Fatalf("updated applications = %#v", updated)
	}
	data := string(mustReadConfigTestFile(t, filepath.Join(cfg.ApplicationsDir(), "app.yaml")))
	if !strings.Contains(data, "keep application comment") || !strings.Contains(data, "encrypt: true") {
		t.Fatalf("unexpected application config:\n%s", data)
	}
	cfg, err = Load(root)
	if err != nil {
		t.Fatal(err)
	}
	apps, err := LoadApplications(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if len(apps[0].Config) != 2 {
		t.Fatalf("config rules = %#v", apps[0].Config)
	}
	parent := apps[0].Config[0]
	if !reflect.DeepEqual(parent.Exclude, []string{"existing", "secret"}) {
		t.Fatalf("parent excludes = %#v", parent.Exclude)
	}
	if parent.Permissions != "0751" || parent.Encrypt {
		t.Fatalf("parent rule changed unexpectedly: %#v", parent)
	}
	child := apps[0].Config[1]
	if child.Source != ".configs/app/themes/secret" || !child.Encrypt ||
		child.Permissions != "0751" {
		t.Fatalf("generated child rule = %#v", child)
	}
	if child.Targets["linux"] != "~/.config/ghostty/themes/secret" ||
		child.Targets["darwin"] != "~/Library/Application Support/ghostty/themes/secret" {
		t.Fatalf("generated child targets = %#v", child.Targets)
	}
	updated, err = EnsureEncryptionRule(cfg, secret)
	if err != nil {
		t.Fatal(err)
	}
	if len(updated) != 0 {
		t.Fatalf("repeat registration changed applications: %#v", updated)
	}
}

func TestEnsureEncryptionRuleStripsTemplateSuffixFromGeneratedTarget(t *testing.T) {
	root := t.TempDir()
	writeEncryptionConfig(t, root, map[string]string{
		"app.yaml": `- name: app
  config:
    - source: .configs/app/themes
      targets:
        linux: /tmp/app/themes
`,
	})
	secret := filepath.Join(root, ".configs", "app", "themes", "secret.tmpl")
	writeEncryptionTestFile(t, secret, "secret")
	cfg, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := EnsureEncryptionRule(cfg, secret); err != nil {
		t.Fatal(err)
	}
	cfg, err = Load(root)
	if err != nil {
		t.Fatal(err)
	}
	apps, err := LoadApplications(cfg)
	if err != nil {
		t.Fatal(err)
	}
	child := apps[0].Config[1]
	if child.Source != ".configs/app/themes/secret.tmpl" ||
		child.Targets["linux"] != "/tmp/app/themes/secret" {
		t.Fatalf("generated template rule = %#v", child)
	}
}

func TestEnsureEncryptionRuleUpdatesExactRuleAndDirectoryExclude(t *testing.T) {
	root := t.TempDir()
	writeEncryptionConfig(t, root, map[string]string{
		"app.yaml": `# keep application comment
- name: app
  config:
    - source: .configs/app/themes
      permissions: "0640"
      targets:
        linux: ~/.config/themes
    - source: .configs/app/themes/secret
      targets:
        linux: ~/.config/themes/secret
`,
	})
	secret := filepath.Join(root, ".configs", "app", "themes", "secret")
	writeEncryptionTestFile(t, secret, "secret")
	cfg, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	updated, err := EnsureEncryptionRule(cfg, secret)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(updated, []string{"app"}) {
		t.Fatalf("updated applications = %#v", updated)
	}
	raw := string(mustReadConfigTestFile(t, filepath.Join(cfg.ApplicationsDir(), "app.yaml")))
	for _, expected := range []string{"keep application comment", "encrypt: true", "exclude:"} {
		if !strings.Contains(raw, expected) {
			t.Fatalf("updated YAML missing %q:\n%s", expected, raw)
		}
	}
	cfg, err = Load(root)
	if err != nil {
		t.Fatal(err)
	}
	apps, err := LoadApplications(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if len(apps[0].Config) != 2 {
		t.Fatalf("config rules = %#v", apps[0].Config)
	}
	if !reflect.DeepEqual(apps[0].Config[0].Exclude, []string{"secret"}) {
		t.Fatalf("directory excludes = %#v", apps[0].Config[0].Exclude)
	}
	exact := apps[0].Config[1]
	if !exact.Encrypt || exact.Targets["linux"] != "~/.config/themes/secret" {
		t.Fatalf("exact rule = %#v", exact)
	}
	updated, err = EnsureEncryptionRule(cfg, secret)
	if err != nil {
		t.Fatal(err)
	}
	if len(updated) != 0 {
		t.Fatalf("repeat registration changed applications: %#v", updated)
	}
}

func TestEnsureEncryptionRulePreservesTemplateExactRule(t *testing.T) {
	root := t.TempDir()
	writeEncryptionConfig(t, root, map[string]string{
		"app.yaml": `- name: app
  config:
    - source: .configs/app/secret.tmpl
      targets:
        linux: ~/.config/app/secret
`,
	})
	secret := filepath.Join(root, ".configs", "app", "secret.tmpl")
	writeEncryptionTestFile(t, secret, "secret")
	cfg, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := EnsureEncryptionRule(cfg, secret); err != nil {
		t.Fatal(err)
	}
	cfg, err = Load(root)
	if err != nil {
		t.Fatal(err)
	}
	apps, err := LoadApplications(cfg)
	if err != nil {
		t.Fatal(err)
	}
	rule := apps[0].Config[0]
	if !rule.Encrypt {
		t.Fatalf("template rule = %#v", rule)
	}
}

func TestEnsureEncryptionRuleUpdatesEveryOwningApplication(t *testing.T) {
	root := t.TempDir()
	writeEncryptionConfig(t, root, map[string]string{
		"first.yaml": `- name: first
  config:
    - source: .configs/shared
      targets:
        linux: /tmp/first
`,
		"second.yaml": `- name: second
  config:
    - source: .configs/shared
      targets:
        linux: /tmp/second
`,
	})
	secret := filepath.Join(root, ".configs", "shared", "secret")
	writeEncryptionTestFile(t, secret, "secret")
	cfg, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	updated, err := EnsureEncryptionRule(cfg, secret)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(updated, []string{"first", "second"}) {
		t.Fatalf("updated applications = %#v", updated)
	}
	cfg, err = Load(root)
	if err != nil {
		t.Fatal(err)
	}
	apps, err := LoadApplications(cfg)
	if err != nil {
		t.Fatal(err)
	}
	for index, app := range apps {
		if len(app.Config) != 2 {
			t.Fatalf("%s config rules = %#v", app.Name, app.Config)
		}
		if !reflect.DeepEqual(app.Config[0].Exclude, []string{"secret"}) {
			t.Fatalf("%s excludes = %#v", app.Name, app.Config[0].Exclude)
		}
		child := app.Config[1]
		wantTarget := []string{"/tmp/first/secret", "/tmp/second/secret"}[index]
		if child.Source != ".configs/shared/secret" || !child.Encrypt ||
			child.Targets["linux"] != wantTarget {
			t.Fatalf("%s child rule = %#v", app.Name, child)
		}
	}
}

func TestEnsureEncryptionRuleRequiresOwningSource(t *testing.T) {
	root := t.TempDir()
	writeEncryptionConfig(t, root, map[string]string{
		"app.yaml": `- name: app
  config:
    - source: .configs/app
      targets:
        linux: /tmp/app
`,
	})
	secret := filepath.Join(root, ".configs", "other", "secret")
	writeEncryptionTestFile(t, secret, "secret")
	cfg, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := EnsureEncryptionRule(cfg, secret); err == nil ||
		!strings.Contains(err.Error(), "does not belong to any application config source") {
		t.Fatalf("unowned encryption error = %v", err)
	}
}

func writeEncryptionConfig(t *testing.T, root string, applications map[string]string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(root, ".dotkit", "applications"), 0o755); err != nil {
		t.Fatal(err)
	}
	configYAML := `project:
  applications_dir: .dotkit/applications
  hosts_dir: .dotkit/hosts
  state_dir: .dotkit/.state
package_managers:
  strategy: priority
  platforms: {linux: [brew]}
  managers: {}
`
	if err := os.WriteFile(filepath.Join(root, ".dotkit", "config.yaml"), []byte(configYAML), 0o644); err != nil {
		t.Fatal(err)
	}
	for name, data := range applications {
		if err := os.WriteFile(filepath.Join(root, ".dotkit", "applications", name), []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func writeEncryptionTestFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o640); err != nil {
		t.Fatal(err)
	}
}

func mustReadConfigTestFile(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}
