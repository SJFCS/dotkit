package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadHostSupportsUnquotedNegatedPatterns(t *testing.T) {
	root := t.TempDir()
	hostFile := filepath.Join(root, "host.yaml")
	data := `- name: macbook
  when:
    os: [linux, !darwin ]
    hostname:
      - !macbook-*
      - !workstation-*
  applications:
    include: [ghostty]
`
	if err := os.WriteFile(hostFile, []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
	hosts, err := LoadHostFile(hostFile)
	if err != nil {
		t.Fatalf("LoadHostFile: %v", err)
	}
	if len(hosts) != 1 {
		t.Fatalf("got %d hosts, want 1", len(hosts))
	}
	osValues := hosts[0].When["os"].([]any)
	if got := osValues[1]; got != "!darwin" {
		t.Fatalf("negated os = %#v, want !darwin", got)
	}
	hostnames := hosts[0].When["hostname"].([]any)
	if got := hostnames[0]; got != "!macbook-*" {
		t.Fatalf("negated hostname = %#v, want !macbook-*", got)
	}
}

func TestLoadApplicationSupportsOriginalYAMLShape(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, ".dotkit", "applications"), 0o755); err != nil {
		t.Fatal(err)
	}
	configYAML := `project:
  applications_dir: .dotkit/applications
  hosts_dir: .dotkit/hosts
  state_dir: .dotkit/.state
package_managers:
  strategy: priority
  platforms:
    linux: [brew, pacman]
  managers: {}
`
	if err := os.WriteFile(filepath.Join(root, ".dotkit", "config.yaml"), []byte(configYAML), 0o644); err != nil {
		t.Fatal(err)
	}
	appYAML := `- name: vscode
  metadata:
    category: ide
    tags: [development, editor]
  packages:
    - pacman: visual-studio-code-bin
    - brew: visual-studio-code
      args: [--cask]
  config:
    - source: .configs/vscode
      permissions: "0755"
      mode: symlink
      exclude:
        - User/settings.json
      targets:
        linux: ~/.config/Code/User
    - source: .configs/vscode/User/settings.json
      encrypt: true
      mode: copy
      targets:
        linux: ~/.config/Code/User/settings.json
`
	if err := os.WriteFile(
		filepath.Join(root, ".dotkit", "applications", "ide.yaml"),
		[]byte(appYAML),
		0o644,
	); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(root)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	apps, err := LoadApplications(cfg)
	if err != nil {
		t.Fatalf("LoadApplications: %v", err)
	}
	if len(apps) != 1 {
		t.Fatalf("got %d apps, want 1", len(apps))
	}
	app := apps[0]
	if len(app.Packages) != 2 {
		t.Fatalf("got %d package declarations, want 2", len(app.Packages))
	}
	if app.Packages[1].Manager != "brew" || app.Packages[1].Package != "visual-studio-code" {
		t.Fatalf("unexpected brew declaration: %#v", app.Packages[1])
	}
	if len(app.Packages[1].Args) != 1 || app.Packages[1].Args[0] != "--cask" {
		t.Fatalf("brew args = %#v", app.Packages[1].Args)
	}
	rule := app.Config[0]
	if rule.Source != ".configs/vscode" || rule.Mode != "symlink" {
		t.Fatalf("unexpected rule: %#v", rule)
	}
	if len(rule.Exclude) != 1 || rule.Exclude[0] != "User/settings.json" {
		t.Fatalf("unexpected excludes: %#v", rule.Exclude)
	}
	if len(app.Config) != 2 || !app.Config[1].Encrypt {
		t.Fatalf("unexpected encrypted rule: %#v", app.Config)
	}
	if rule.Permissions != "0755" {
		t.Fatalf("permissions = %q, want 0755", rule.Permissions)
	}
	if want := filepath.Join(root, ".configs", "vscode"); cfg.ResolveSourcePath(rule.Source) != want {
		t.Fatalf("resolved source = %q, want %q", cfg.ResolveSourcePath(rule.Source), want)
	}
}

func TestConfigResolvesPathsRelativeToRepositoryRoot(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, ".dotkit"), 0o755); err != nil {
		t.Fatal(err)
	}
	data := `project:
  applications_dir: .dotkit/applications
  hosts_dir: .dotkit/hosts
  hooks_dir: .dotkit/hooks
  state_dir: .custom-state
`
	if err := os.WriteFile(filepath.Join(root, ".dotkit", "config.yaml"), []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.DotfileDir() != root {
		t.Fatalf("dotfile dir = %q, want %q", cfg.DotfileDir(), root)
	}
	if cfg.StateDir() != filepath.Join(root, ".custom-state") {
		t.Fatalf("state dir = %q", cfg.StateDir())
	}
}

func TestLoadApplicationsRejectsLegacyEncryptionList(t *testing.T) {
	root := t.TempDir()
	writeEncryptionConfig(t, root, map[string]string{
		"app.yaml": `- name: app
  encryption:
    - .configs/app/secret
  config:
    - source: .configs/app
      targets:
        linux: /tmp/app
`,
	})
	cfg, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := LoadApplications(cfg); err == nil ||
		!strings.Contains(err.Error(), "removed application-level encryption list") {
		t.Fatalf("legacy encryption list error = %v", err)
	}
}

func TestLoadApplicationsRejectsEncryptedSymlinkRules(t *testing.T) {
	for _, testCase := range []struct {
		name string
		rule string
	}{
		{
			name: "explicit symlink",
			rule: "      encrypt: true\n      mode: symlink\n",
		},
		{
			name: "default symlink",
			rule: "      encrypt: true\n",
		},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			root := t.TempDir()
			writeEncryptionConfig(t, root, map[string]string{
				"app.yaml": `- name: app
  config:
    - source: .configs/app/secret
` + testCase.rule + `      targets:
        linux: /tmp/app/secret
`,
			})
			cfg, err := Load(root)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := LoadApplications(cfg); err == nil ||
				!strings.Contains(err.Error(), "use copy or template") {
				t.Fatalf("encrypted mode error = %v", err)
			}
		})
	}
}

func TestLoadApplicationsAllowsEncryptedCopyAndTemplateRules(t *testing.T) {
	root := t.TempDir()
	writeEncryptionConfig(t, root, map[string]string{
		"app.yaml": `- name: app
  config:
    - source: .configs/app/copy
      encrypt: true
      mode: copy
      targets:
        linux: /tmp/app/copy
    - source: .configs/app/template
      encrypt: true
      mode: template
      targets:
        linux: /tmp/app/template
`,
	})
	cfg, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	apps, err := LoadApplications(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if len(apps) != 1 || len(apps[0].Config) != 2 ||
		!apps[0].Config[0].Encrypt || !apps[0].Config[1].Encrypt {
		t.Fatalf("encrypted rules = %#v", apps)
	}
}

func TestValidateApplicationRejectsEscapingExclude(t *testing.T) {
	app := &Application{
		Name: "app",
		Config: ConfigRules{{
			Source:  ".configs/app",
			Exclude: []string{"../outside"},
			Targets: map[string]string{"linux": "/tmp/app"},
		}},
	}
	if err := ValidateApplication(app); err == nil ||
		!strings.Contains(err.Error(), "invalid exclude") {
		t.Fatalf("escaping exclude error = %v", err)
	}
}

func TestValidateApplicationRejectsRemovedHookPhases(t *testing.T) {
	app := &Application{
		Name: "app",
		Hooks: map[string]HookList{
			"pre_deploy": {{Run: "echo old"}},
		},
	}
	if err := ValidateApplication(app); err == nil ||
		!strings.Contains(err.Error(), "unsupported hook phase") {
		t.Fatalf("removed hook phase error = %v", err)
	}
}

func TestValidatePermissions(t *testing.T) {
	for _, valid := range []string{"", "0644", "0755", "0777"} {
		if err := ValidatePermissions(valid); err != nil {
			t.Errorf("ValidatePermissions(%q): %v", valid, err)
		}
	}
	for _, invalid := range []string{"888", "07555", "rwx", "1000"} {
		if err := ValidatePermissions(invalid); err == nil {
			t.Errorf("ValidatePermissions(%q) succeeded, want error", invalid)
		}
	}
}

func TestResolveTargetPathUsesRepositoryRoot(t *testing.T) {
	root := t.TempDir()
	cfg := &Config{Root: root}
	want := filepath.Join(root, "targets", "app")
	if got := cfg.ResolveTargetPath("targets/app"); got != want {
		t.Fatalf("target path = %q, want %q", got, want)
	}
	if got := cfg.ResolveSourcePath(".configs/app"); got != filepath.Join(root, ".configs", "app") {
		t.Fatalf("source path = %q", got)
	}
}

func TestAddConfigRulePreservesPackagesNode(t *testing.T) {
	file := filepath.Join(t.TempDir(), "tool.yaml")
	data := `# keep this comment
- name: tool
  packages:
    - brew: tool
      args: [--cask]
  metadata:
    tag: keep
`
	if err := os.WriteFile(file, []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
	rule := ConfigRule{
		Source:      ".configs/tool/tool",
		Permissions: "0755",
		Mode:        "copy",
		Targets:     map[string]string{"linux": "~/.config/tool"},
	}
	if err := AddConfigRule(file, "tool", rule, false); err != nil {
		t.Fatal(err)
	}
	content, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	text := string(content)
	for _, expected := range []string{
		"# keep this comment",
		"packages:",
		"brew: tool",
		"permissions: \"0755\"",
		"source: .configs/tool/tool",
	} {
		if !strings.Contains(text, expected) {
			t.Fatalf("updated YAML missing %q:\n%s", expected, text)
		}
	}
}
