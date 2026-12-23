package cli

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"dotkit/internal/config"
	"dotkit/internal/state"
)

func TestMain(m *testing.M) {
	configHome, err := os.MkdirTemp("", "dotkit-test-config-")
	if err != nil {
		panic(err)
	}
	if runtime.GOOS == "windows" {
		_ = os.Setenv("APPDATA", configHome)
	} else {
		_ = os.Setenv("XDG_CONFIG_HOME", configHome)
	}
	code := m.Run()
	_ = os.RemoveAll(configHome)
	os.Exit(code)
}

func TestApplyUnapplyRestoreAndKeepConfigDefinitions(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX mode assertions")
	}
	root := t.TempDir()
	target := filepath.Join(t.TempDir(), "config")
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, []byte("original-content"), 0o600); err != nil {
		t.Fatal(err)
	}
	source := filepath.Join(root, ".configs", "app", "config")
	writeTestFile(t, source, "managed-content", 0o644)
	appYAML := fmt.Sprintf(`- name: app
  config:
    - source: .configs/app/config
      permissions: "0640"
      targets:
        linux: %q
`, target)
	root = createRepo(t, root, appYAML, "", "")
	configPath := filepath.Join(root, ".dotkit", "config.yaml")
	appPath := filepath.Join(root, ".dotkit", "applications", "app.yaml")
	configBefore := mustRead(t, configPath)
	appBefore := mustRead(t, appPath)

	code, _, stderr := runCLI(root, "", "apply", "-f", ".dotkit/hosts/test.yaml", "--yes")
	if code != 0 {
		t.Fatalf("apply failed: %s", stderr)
	}
	assertFileContent(t, target, "managed-content")
	assertFileMode(t, target, 0o640)

	code, _, stderr = runCLI(root, "", "unapply", "-f", ".dotkit/hosts/test.yaml", "--yes")
	if code != 0 {
		t.Fatalf("unapply failed: %s", stderr)
	}
	assertFileContent(t, target, "original-content")
	assertFileMode(t, target, 0o600)
	if string(mustRead(t, configPath)) != string(configBefore) {
		t.Fatal("unapply modified .dotkit/config.yaml")
	}
	if string(mustRead(t, appPath)) != string(appBefore) {
		t.Fatal("unapply modified application declaration")
	}

	if code, _, stderr := runCLI(root, "", "apply", "-f", ".dotkit/hosts/test.yaml", "--yes"); code != 0 {
		t.Fatalf("second apply failed: %s", stderr)
	}
	writeTestFile(t, target, "user-edited", 0o644)
	if code, _, _ := runCLI(root, "", "unapply", "-f", ".dotkit/hosts/test.yaml", "--yes"); code == 0 {
		t.Fatal("unapply succeeded for a user-modified target without --force")
	}
	assertFileContent(t, target, "user-edited")
	if code, _, stderr := runCLI(root, "", "unapply", "-f", ".dotkit/hosts/test.yaml", "--yes", "--force"); code != 0 {
		t.Fatalf("forced unapply failed: %s", stderr)
	}
	assertFileContent(t, target, "original-content")
	if !directoryContains(t, filepath.Join(root, ".dotkit", ".state", "backups"), "user-edited") {
		t.Fatal("forced unapply did not back up the modified target")
	}
}

func TestApplySkipsSatisfiedDeployment(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(t.TempDir(), "themes")
	source := filepath.Join(root, ".configs", "ghostty", "themes")
	writeTestFile(t, filepath.Join(source, "omniwm-dark"), "dark", 0o644)
	appYAML := fmt.Sprintf(`- name: ghostty
  config:
    - source: .configs/ghostty/themes
      targets:
        linux: %q
`, target)
	hostYAML := `- name: test
  when:
    os: [linux]
  applications:
    include: [ghostty]
`
	root = createRepo(t, root, appYAML, hostYAML, "")

	code, stdout, stderr := runCLI(root, "", "apply", "-f", ".dotkit/hosts/test.yaml", "--yes")
	if code != 0 {
		t.Fatalf("first apply failed: %s", stderr)
	}
	if !strings.Contains(stdout, "Config deploy") {
		t.Fatalf("first apply plan did not include deployment:\n%s", stdout)
	}
	deployed, err := os.Lstat(filepath.Join(target, "omniwm-dark"))
	if err != nil {
		t.Fatal(err)
	}
	if !deployed.Mode().IsRegular() {
		t.Fatalf("deployed mode = %s, want regular file", deployed.Mode())
	}
	assertFileContent(t, filepath.Join(target, "omniwm-dark"), "dark")

	code, stdout, stderr = runCLI(root, "", "apply", "-f", ".dotkit/hosts/test.yaml", "--dry-run")
	if code != 0 {
		t.Fatalf("repeated apply failed: %s", stderr)
	}
	if !strings.Contains(stdout, "No operations to run") {
		t.Fatalf("repeated apply did not become a no-op:\n%s", stdout)
	}
	if strings.Contains(stdout, "[deploy-") {
		t.Fatalf("repeated apply still planned a deployment:\n%s", stdout)
	}

	if err := os.Remove(filepath.Join(target, "omniwm-dark")); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, filepath.Join(target, "omniwm-dark"), "replacement", 0o644)
	code, stdout, stderr = runCLI(root, "", "apply", "-f", ".dotkit/hosts/test.yaml", "--dry-run")
	if code != 0 {
		t.Fatalf("drifted apply failed: %s", stderr)
	}
	if !strings.Contains(stdout, "[deploy-") {
		t.Fatalf("drifted target did not replan deployment:\n%s", stdout)
	}
}

func TestAddOnlyRegistersAndReplaceDoesNotTouchPackages(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX mode assertions")
	}
	base := t.TempDir()
	root := filepath.Join(base, "repo")
	actual := filepath.Join(base, "home", "tool.conf")
	writeTestFile(t, actual, "actual-content", 0o755)
	appYAML := `- name: tool
  packages:
    - nonexistent-manager: impossible-package
  metadata:
    tag: keep
`
	root = createRepo(t, root, appYAML, "", "")
	if err := os.Rename(
		filepath.Join(root, ".dotkit", "applications", "app.yaml"),
		filepath.Join(root, ".dotkit", "applications", "tool.yaml"),
	); err != nil {
		t.Fatal(err)
	}
	appPath := filepath.Join(root, ".dotkit", "applications", "tool.yaml")

	code, _, stderr := runCLI(root, "", "add", "--name", "tool",
		"--permissions", "0755", actual)
	if code != 0 {
		t.Fatalf("add failed: %s", stderr)
	}
	if _, err := os.Stat(filepath.Join(root, ".dotkit", ".state")); !os.IsNotExist(err) {
		t.Fatalf("normal add created execution state: %v", err)
	}
	assertFileContent(t, actual, "actual-content")
	repoSource := filepath.Join(root, ".configs", "tool", "tool.conf")
	assertFileContent(t, repoSource, "actual-content")
	appData := string(mustRead(t, appPath))
	for _, expected := range []string{"nonexistent-manager: impossible-package", "tag: keep", "permissions: \"0755\""} {
		if !strings.Contains(appData, expected) {
			t.Fatalf("application YAML missing %q:\n%s", expected, appData)
		}
	}
	hostPath := filepath.Join(root, ".dotkit", "hosts", "test.yaml")
	if count := hostApplicationCount(t, root, "test", "tool"); count != 1 {
		t.Fatalf("local host contains tool %d times, want 1", count)
	}
	global, err := config.LoadGlobal()
	if err != nil {
		t.Fatal(err)
	}
	if global.Host != "test" {
		t.Fatalf("global host = %q, want test", global.Host)
	}

	code, _, stderr = runCLI(root, "", "add", "--name", "tool",
		"--permissions", "0755", "--replace", "--on-conflict", "overwrite", actual)
	if code != 0 {
		t.Fatalf("add --replace failed without a valid package manager: %s", stderr)
	}
	assertFileContent(t, actual, "actual-content")
	appData = string(mustRead(t, appPath))
	if !strings.Contains(appData, "nonexistent-manager: impossible-package") {
		t.Fatalf("add --replace modified packages:\n%s", appData)
	}
	if count := hostApplicationCount(t, root, "test", "tool"); count != 1 {
		t.Fatalf("repeated add wrote duplicate host include: %d", count)
	}
	if _, err := os.Stat(hostPath); err != nil {
		t.Fatal(err)
	}
}

func TestAddUpdatesConfiguredLocalHostOnly(t *testing.T) {
	isolateCLIConfig(t)
	root := createRepo(t, filepath.Join(t.TempDir(), "repo"), "", "", "")
	otherPath := filepath.Join(root, ".dotkit", "hosts", "other.yaml")
	writeTestFile(t, otherPath, `- name: other
  when:
    os: [linux]
  applications:
    include: []
`, 0o644)
	if err := config.SaveGlobal(config.Global{Workdir: root, Host: "other"}); err != nil {
		t.Fatal(err)
	}
	actual := filepath.Join(t.TempDir(), "tool.conf")
	writeTestFile(t, actual, "managed", 0o644)

	code, _, stderr := runRawApp(
		newTestApp(t.TempDir(), ""),
		"add", "--name", "tool", actual,
	)
	if code != 0 {
		t.Fatalf("add failed: %s", stderr)
	}
	if hostApplicationCount(t, root, "other", "tool") != 1 {
		t.Fatal("configured local host was not updated")
	}
	if count := hostApplicationCount(t, root, "test", "tool"); count != 0 {
		t.Fatalf("add updated a different host %d times", count)
	}
}

func TestAddPreservesOriginalConfigSubpath(t *testing.T) {
	isolateCLIConfig(t)
	base := t.TempDir()
	root := createRepo(t, filepath.Join(base, "repo"), "", "", "")
	actual := filepath.Join(base, "home", ".config", "ghostty", "themes", "omniwm-dark")
	writeTestFile(t, filepath.Join(actual, "colors.toml"), "theme", 0o644)

	code, _, stderr := runCLI(root, "", "add", actual)
	if code != 0 {
		t.Fatalf("add failed: %s", stderr)
	}

	repoSource := filepath.Join(root, ".configs", "ghostty", "themes", "omniwm-dark")
	assertFileContent(t, filepath.Join(repoSource, "colors.toml"), "theme")
	if _, err := os.Stat(filepath.Join(root, ".configs", "ghostty", "omniwm-dark")); !os.IsNotExist(err) {
		t.Fatalf("add dropped the themes directory: %v", err)
	}
	appData := string(mustRead(t, filepath.Join(root, ".dotkit", "applications", "ghostty.yaml")))
	for _, expected := range []string{
		"source: .configs/ghostty/themes/omniwm-dark",
		"linux: " + actual,
	} {
		if !strings.Contains(appData, expected) {
			t.Fatalf("application YAML missing %q:\n%s", expected, appData)
		}
	}
}

func TestAddTemplateKeepsSourceSuffixAndDeploysWithoutIt(t *testing.T) {
	isolateCLIConfig(t)
	base := t.TempDir()
	root := createRepo(t, filepath.Join(base, "repo"), "", "", "")
	actual := filepath.Join(base, "home", ".config", "app", "config.tmpl")
	writeTestFile(t, actual, "os={{ .Host.os }}", 0o640)

	code, _, stderr := runCLI(root, "", "add", "--replace", actual)
	if code != 0 {
		t.Fatalf("add failed: %s", stderr)
	}

	repoSource := filepath.Join(root, ".configs", "app", "config.tmpl")
	assertFileContent(t, repoSource, "os={{ .Host.os }}")
	target := filepath.Join(filepath.Dir(actual), "config")
	assertFileContent(t, target, "os=linux")
	if _, err := os.Lstat(actual); err != nil {
		t.Fatalf("original template source was changed: %v", err)
	}
	appData := string(mustRead(t, filepath.Join(root, ".dotkit", "applications", "app.yaml")))
	for _, expected := range []string{
		"source: .configs/app/config.tmpl",
		"linux: " + target,
	} {
		if !strings.Contains(appData, expected) {
			t.Fatalf("application YAML missing %q:\n%s", expected, appData)
		}
	}
}

func TestLocalRepoSourcePreservesOriginalPath(t *testing.T) {
	base := t.TempDir()
	cfg := &config.Config{Root: filepath.Join(base, "repo")}
	home := filepath.Join(base, "home")
	cases := []struct {
		name    string
		source  string
		app     string
		isDir   bool
		wantRel string
	}{
		{
			name:    "nested config directory",
			source:  filepath.Join(home, ".config", "ghostty", "themes", "omniwm-dark"),
			app:     "ghostty",
			isDir:   true,
			wantRel: ".configs/ghostty/themes/omniwm-dark",
		},
		{
			name:    "nested config file",
			source:  filepath.Join(home, ".config", "ghostty", "themes", "omniwm-dark", "colors.toml"),
			app:     "ghostty",
			isDir:   false,
			wantRel: ".configs/ghostty/themes/omniwm-dark/colors.toml",
		},
		{
			name:    "config app root",
			source:  filepath.Join(home, ".config", "ghostty"),
			app:     "ghostty",
			isDir:   true,
			wantRel: ".configs/ghostty",
		},
		{
			name:    "external directory",
			source:  filepath.Join(home, "themes"),
			app:     "ghostty",
			isDir:   true,
			wantRel: ".configs/ghostty/themes",
		},
		{
			name:    "external app-named directory",
			source:  filepath.Join(home, "ghostty"),
			app:     "ghostty",
			isDir:   true,
			wantRel: ".configs/ghostty",
		},
		{
			name:    "external file",
			source:  filepath.Join(home, "tool.conf"),
			app:     "tool",
			isDir:   false,
			wantRel: ".configs/tool/tool.conf",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			repoSource, relative := localRepoSource(cfg, tc.app, tc.source, tc.isDir)
			if relative != tc.wantRel {
				t.Fatalf("relative source = %q, want %q", relative, tc.wantRel)
			}
			wantRepoSource := filepath.Join(cfg.Root, filepath.FromSlash(tc.wantRel))
			if repoSource != wantRepoSource {
				t.Fatalf("repository source = %q, want %q", repoSource, wantRepoSource)
			}
		})
	}
}

func TestAddFailsBeforeMutationWhenConfiguredHostIsMissing(t *testing.T) {
	isolateCLIConfig(t)
	root := createRepo(t, filepath.Join(t.TempDir(), "repo"), "", "", "")
	if err := config.SaveGlobal(config.Global{Workdir: root, Host: "missing"}); err != nil {
		t.Fatal(err)
	}
	actual := filepath.Join(t.TempDir(), "tool.conf")
	writeTestFile(t, actual, "managed", 0o644)

	code, _, stderr := runRawApp(
		newTestApp(t.TempDir(), ""),
		"add", "--name", "tool", actual,
	)
	if code == 0 || !strings.Contains(stderr, "missing") {
		t.Fatalf("add code = %d, stderr = %s", code, stderr)
	}
	if _, err := os.Stat(filepath.Join(root, ".configs", "tool", "tool.conf")); !os.IsNotExist(err) {
		t.Fatalf("failed add copied source into repository: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, ".dotkit", "applications", "tool.yaml")); !os.IsNotExist(err) {
		t.Fatalf("failed add wrote application declaration: %v", err)
	}
}

func TestLaterAddRestoresLocalHostInclude(t *testing.T) {
	isolateCLIConfig(t)
	root := createRepo(t, filepath.Join(t.TempDir(), "repo"), "", "", "")
	if err := config.SaveGlobal(config.Global{Workdir: root}); err != nil {
		t.Fatal(err)
	}
	actual := filepath.Join(t.TempDir(), "tool.conf")
	writeTestFile(t, actual, "managed", 0o644)
	code, _, stderr := runRawApp(
		newTestApp(t.TempDir(), ""),
		"add", "--name", "tool", actual,
	)
	if code != 0 {
		t.Fatalf("initial add failed: %s", stderr)
	}
	hostPath := filepath.Join(root, ".dotkit", "hosts", "test.yaml")
	writeTestFile(t, hostPath, `- name: test
  when:
    os: [linux]
  applications:
    include: [app]
`, 0o644)

	code, _, stderr = runRawApp(
		newTestApp(t.TempDir(), ""),
		"add", "--name", "tool", "--on-conflict", "overwrite", actual,
	)
	if code != 0 {
		t.Fatalf("later add failed: %s", stderr)
	}
	if count := hostApplicationCount(t, root, "test", "tool"); count != 1 {
		t.Fatalf("later add restored tool include %d times, want 1", count)
	}
}

func TestEncryptDecryptClassifiesConfiguredFilesInPlace(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell encryption adapter")
	}
	root := t.TempDir()
	script := writeEncryptionScript(t)
	appYAML := `- name: app
  config:
    - source: .configs/app/secret
      encrypt: true
      targets:
        linux: /tmp/first
    - source: .configs/app/plain
      targets:
        linux: /tmp/plain
`
	root = createRepo(t, root, appYAML, "", script)
	source := filepath.Join(root, ".configs", "app", "secret")
	plain := filepath.Join(root, ".configs", "app", "plain")
	writeTestFile(t, source, "secret", 0o751)
	writeTestFile(t, plain, "plain", 0o640)

	code, _, stderr := runCLI(root, "", "encrypt", "--root", root)
	if code != 0 {
		t.Fatalf("encrypt failed: %s", stderr)
	}
	assertFileContent(t, source, "CIPHER:\nsecret")
	assertFileMode(t, source, 0o751)
	assertFileContent(t, plain, "plain")
	cfg, err := config.Load(root)
	if err != nil {
		t.Fatal(err)
	}
	apps, err := config.LoadApplications(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if !apps[0].Config[0].Encrypt || apps[0].Config[1].Encrypt {
		t.Fatalf("encrypted flags = %#v", apps[0].Config)
	}

	code, stdout, stderr := runCLI(root, "", "encrypt", "--root", root)
	if code != 0 {
		t.Fatalf("repeated encrypt failed: %s", stderr)
	}
	if !strings.Contains(stdout, "No plaintext files need encryption") {
		t.Fatalf("repeated encrypt output = %q", stdout)
	}
	assertFileContent(t, source, "CIPHER:\nsecret")

	code, _, stderr = runCLI(root, "", "decrypt", "--root", root)
	if code != 0 {
		t.Fatalf("decrypt failed: %s", stderr)
	}
	assertFileContent(t, source, "secret")
	assertFileMode(t, source, 0o751)
	cfg, err = config.Load(root)
	if err != nil {
		t.Fatal(err)
	}
	apps, err = config.LoadApplications(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if !apps[0].Config[0].Encrypt {
		t.Fatal("decrypt removed the rule-level encrypt flag")
	}
	if _, err := os.Stat(source + ".dec"); !os.IsNotExist(err) {
		t.Fatalf("decrypt created a sidecar: %v", err)
	}

	writeTestFile(t, source, "changed", 0o751)
	code, _, stderr = runCLI(root, "", "encrypt", "--root", root)
	if code != 0 {
		t.Fatalf("re-encrypt failed: %s", stderr)
	}
	assertFileContent(t, source, "CIPHER:\nchanged")
}

func TestExplicitEncryptionOnlyTransformsNamedFileAndRegistersIt(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell encryption adapter")
	}
	root := t.TempDir()
	script := writeEncryptionScript(t)
	appYAML := `# keep the application comment
- name: app
  config:
    - source: .configs/app
      permissions: "0751"
      exclude:
        - existing
      targets:
        linux: /tmp/app-tree
`
	root = createRepo(t, root, appYAML, "", script)
	first := filepath.Join(root, ".configs", "app", "first")
	second := filepath.Join(root, ".configs", "app", "second")
	existing := filepath.Join(root, ".configs", "app", "existing")
	writeTestFile(t, first, "first", 0o751)
	writeTestFile(t, second, "second", 0o640)
	writeTestFile(t, existing, "existing", 0o644)
	appPath := filepath.Join(root, ".dotkit", "applications", "app.yaml")

	code, _, stderr := runCLI(root, "", "encrypt", "--root", root, first)
	if code != 0 {
		t.Fatalf("explicit encrypt failed: %s", stderr)
	}
	assertFileContent(t, first, "CIPHER:\nfirst")
	assertFileMode(t, first, 0o751)
	assertFileContent(t, second, "second")
	assertFileContent(t, existing, "existing")
	appData := string(mustRead(t, appPath))
	if !strings.Contains(appData, "keep the application comment") ||
		strings.Contains(appData, ".configs/app/second") {
		t.Fatalf("unexpected application config:\n%s", appData)
	}
	cfg, err := config.Load(root)
	if err != nil {
		t.Fatal(err)
	}
	apps, err := config.LoadApplications(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if len(apps[0].Config) != 2 {
		t.Fatalf("config rules = %#v", apps[0].Config)
	}
	parent := apps[0].Config[0]
	if parent.Permissions != "0751" ||
		len(parent.Exclude) != 2 || parent.Exclude[0] != "existing" ||
		parent.Exclude[1] != "first" {
		t.Fatalf("updated parent rule = %#v", parent)
	}
	child := apps[0].Config[1]
	if child.Source != ".configs/app/first" || !child.Encrypt ||
		child.Permissions != "0751" ||
		child.Targets["linux"] != "/tmp/app-tree/first" {
		t.Fatalf("generated child rule = %#v", child)
	}
	code, stdout, stderr := runCLI(root, "", "encrypt", "--root", root, first)
	if code != 0 {
		t.Fatalf("repeated explicit encrypt failed: %s", stderr)
	}
	if !strings.Contains(stdout, "Already encrypted; skipping") {
		t.Fatalf("repeated explicit encrypt output = %q", stdout)
	}
	assertFileContent(t, first, "CIPHER:\nfirst")

	code, _, stderr = runCLI(root, "", "decrypt", "--root", root, first)
	if code != 0 {
		t.Fatalf("explicit decrypt failed: %s", stderr)
	}
	assertFileContent(t, first, "first")
	cfg, err = config.Load(root)
	if err != nil {
		t.Fatal(err)
	}
	apps, err = config.LoadApplications(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if len(apps[0].Config) != 2 || !apps[0].Config[1].Encrypt {
		t.Fatalf("decrypt removed the generated encrypted rule: %#v", apps[0].Config)
	}
	if _, err := os.Stat(first + ".dec"); !os.IsNotExist(err) {
		t.Fatalf("decrypt created a sidecar: %v", err)
	}

	code, _, stderr = runCLI(root, "", "decrypt", "--root", root, second)
	if code == 0 || !strings.Contains(stderr, "not configured") {
		t.Fatalf("unregistered decrypt = %d, stderr %q", code, stderr)
	}
	assertFileContent(t, second, "second")
}

func TestPackageLifecycleUsesInstalledCheckAndUninstallsOnUnapply(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX package manager script")
	}
	root := t.TempDir()
	target := filepath.Join(t.TempDir(), "config")
	source := filepath.Join(root, ".configs", "app", "config")
	writeTestFile(t, source, "managed", 0o644)
	appYAML := fmt.Sprintf(`- name: app
  packages:
    - testmgr: widget
      args: [--flag]
  config:
    - source: .configs/app/config
      targets:
        linux: %q
`, target)
	root = createRepo(t, root, appYAML, "", "")
	logPath := filepath.Join(t.TempDir(), "packages.log")
	markerPath := filepath.Join(t.TempDir(), "installed.marker")
	script := writePackageManagerScript(t, logPath, markerPath)
	t.Setenv("DOTKIT_PACKAGE_LOG", logPath)
	writePackageConfig(t, root, script, false)

	if code, _, stderr := runCLI(root, "", "apply", "-f", ".dotkit/hosts/test.yaml", "--yes"); code != 0 {
		t.Fatalf("first apply failed: %s", stderr)
	}
	firstLog := string(mustRead(t, logPath))
	if strings.Count(firstLog, "install widget --flag") != 1 {
		t.Fatalf("expected one install command, log:\n%s", firstLog)
	}
	if strings.Contains(firstLog, "update") || strings.Contains(firstLog, "upgrade") {
		t.Fatalf("apply ran update/upgrade:\n%s", firstLog)
	}
	if code, _, stderr := runCLI(root, "", "apply", "-f", ".dotkit/hosts/test.yaml", "--yes"); code != 0 {
		t.Fatalf("second apply failed: %s", stderr)
	}
	secondLog := string(mustRead(t, logPath))
	if strings.Count(secondLog, "install widget --flag") != 1 {
		t.Fatalf("installed check did not suppress reinstall:\n%s", secondLog)
	}
	appPath := filepath.Join(root, ".dotkit", "applications", "app.yaml")
	appBefore := mustRead(t, appPath)
	if code, _, stderr := runCLI(root, "", "unapply", "-f", ".dotkit/hosts/test.yaml", "--yes"); code != 0 {
		t.Fatalf("unapply failed: %s", stderr)
	}
	if !strings.Contains(string(mustRead(t, logPath)), "uninstall widget") {
		t.Fatalf("unapply did not uninstall package:\n%s", string(mustRead(t, logPath)))
	}
	if string(mustRead(t, appPath)) != string(appBefore) {
		t.Fatal("package lifecycle modified the application declaration")
	}
}

func TestPackageWithoutInstalledCheckIsIdempotentAndUninstallsOnUnapply(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX package manager script")
	}
	root := t.TempDir()
	target := filepath.Join(t.TempDir(), "config")
	source := filepath.Join(root, ".configs", "app", "config")
	writeTestFile(t, source, "managed", 0o644)
	appYAML := fmt.Sprintf(`- name: app
  packages:
    - testmgr: widget
  config:
    - source: .configs/app/config
      targets:
        linux: %q
`, target)
	root = createRepo(t, root, appYAML, "", "")
	logPath := filepath.Join(t.TempDir(), "packages.log")
	script := writePackageManagerScript(t, logPath, filepath.Join(t.TempDir(), "unused.marker"))
	t.Setenv("DOTKIT_PACKAGE_LOG", logPath)
	writePackageConfig(t, root, script, true)

	for iteration := 0; iteration < 2; iteration++ {
		if code, _, stderr := runCLI(root, "", "apply", "-f", ".dotkit/hosts/test.yaml", "--yes"); code != 0 {
			t.Fatalf("apply %d failed: %s", iteration+1, stderr)
		}
	}
	if count := strings.Count(string(mustRead(t, logPath)), "install widget"); count != 2 {
		t.Fatalf("install count = %d, want 2 without installed check:\n%s", count, string(mustRead(t, logPath)))
	}
	code, _, stderr := runCLI(root, "", "unapply", "-f", ".dotkit/hosts/test.yaml", "--yes")
	if code != 0 {
		t.Fatalf("unapply failed: %s", stderr)
	}
	if !strings.Contains(string(mustRead(t, logPath)), "uninstall widget") {
		t.Fatalf("unapply did not uninstall package:\n%s", string(mustRead(t, logPath)))
	}
}

func TestUnapplyUninstallsPreinstalledPackage(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX package manager script")
	}
	root := t.TempDir()
	appYAML := `- name: app
  packages:
    - testmgr: widget
`
	root = createRepo(t, root, appYAML, "", "")
	logPath := filepath.Join(t.TempDir(), "packages.log")
	markerPath := filepath.Join(t.TempDir(), "installed.marker")
	script := writePackageManagerScript(t, logPath, markerPath)
	t.Setenv("DOTKIT_PACKAGE_LOG", logPath)
	writePackageConfig(t, root, script, false)
	writeTestFile(t, markerPath, "installed", 0o644)

	if code, _, stderr := runCLI(root, "", "apply", "-f", ".dotkit/hosts/test.yaml", "--yes"); code != 0 {
		t.Fatalf("apply failed: %s", stderr)
	}
	applyLog := string(mustRead(t, logPath))
	if strings.Contains(applyLog, "install widget") {
		t.Fatalf("apply reinstalled an existing package:\n%s", applyLog)
	}
	if code, _, stderr := runCLI(root, "", "unapply", "-f", ".dotkit/hosts/test.yaml", "--yes"); code != 0 {
		t.Fatalf("unapply failed: %s", stderr)
	}
	if !strings.Contains(string(mustRead(t, logPath)), "uninstall widget") {
		t.Fatalf("unapply did not uninstall preinstalled package:\n%s", string(mustRead(t, logPath)))
	}
}

func TestUnapplyUsesDeclarationsWhenPackageStateIsMissing(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX package manager script")
	}
	root := t.TempDir()
	appYAML := `- name: app
  packages:
    - testmgr: widget
`
	root = createRepo(t, root, appYAML, "", "")
	logPath := filepath.Join(t.TempDir(), "packages.log")
	markerPath := filepath.Join(t.TempDir(), "installed.marker")
	script := writePackageManagerScript(t, logPath, markerPath)
	t.Setenv("DOTKIT_PACKAGE_LOG", logPath)
	writePackageConfig(t, root, script, false)
	writeTestFile(t, markerPath, "installed", 0o644)

	if code, _, stderr := runCLI(
		root,
		"",
		"unapply",
		"-f",
		".dotkit/hosts/test.yaml",
		"--skip-config",
		"--yes",
	); code != 0 {
		t.Fatalf("unapply failed: %s", stderr)
	}
	if !strings.Contains(string(mustRead(t, logPath)), "uninstall widget") {
		t.Fatalf("unapply skipped declared package without state:\n%s", string(mustRead(t, logPath)))
	}
}

func TestHookLifecycleWrapsApplyAndUnapply(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell hook test")
	}
	root := t.TempDir()
	target := filepath.Join(t.TempDir(), "config")
	source := filepath.Join(root, ".configs", "app", "config")
	writeTestFile(t, source, "managed", 0o644)
	hookLog := filepath.Join(t.TempDir(), "hooks.log")
	recordScript := filepath.Join(root, ".dotkit", "hooks", "record.sh")
	writeTestFile(
		t,
		recordScript,
		fmt.Sprintf(
			"#!/bin/sh\nif [ -e \"$2\" ]; then state=exists; else state=missing; fi\nprintf '%%s:%%s\\n' \"$1\" \"$state\" >> %q\n",
			hookLog,
		),
		0o755,
	)
	appYAML := fmt.Sprintf(`- name: app
  packages:
    - testmgr: widget
  config:
    - source: .configs/app/config
      targets:
        linux: %q
  hooks:
    pre_install:
      - run: ./.dotkit/hooks/record.sh pre_install %q
    post_install:
      - run: ./.dotkit/hooks/record.sh post_install %q
    pre_uninstall:
      - run: ./.dotkit/hooks/record.sh pre_uninstall %q
    post_uninstall:
      - run: ./.dotkit/hooks/record.sh post_uninstall %q
`, target, target, target, target, target)
	root = createRepo(t, root, appYAML, "", "")
	logPath := filepath.Join(t.TempDir(), "packages.log")
	markerPath := filepath.Join(t.TempDir(), "installed.marker")
	script := writePackageManagerScript(t, logPath, markerPath)
	t.Setenv("DOTKIT_PACKAGE_LOG", logPath)
	writePackageConfig(t, root, script, false)

	if code, _, stderr := runCLI(root, "", "apply", "-f", ".dotkit/hosts/test.yaml", "--yes"); code != 0 {
		t.Fatalf("apply failed: %s", stderr)
	}
	if got, want := string(mustRead(t, hookLog)), "pre_install:missing\npost_install:exists\n"; got != want {
		t.Fatalf("apply hook order = %q, want %q", got, want)
	}
	assertFileContent(t, target, "managed")
	if !strings.Contains(string(mustRead(t, logPath)), "install widget") {
		t.Fatalf("apply did not install package:\n%s", string(mustRead(t, logPath)))
	}
	assertHookRecords(t, root, map[string]bool{
		"pre_install":  true,
		"post_install": true,
	})

	if err := os.WriteFile(hookLog, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if code, _, stderr := runCLI(root, "", "unapply", "-f", ".dotkit/hosts/test.yaml", "--yes"); code != 0 {
		t.Fatalf("unapply failed: %s", stderr)
	}
	if got, want := string(mustRead(t, hookLog)), "pre_uninstall:exists\npost_uninstall:missing\n"; got != want {
		t.Fatalf("unapply hook order = %q, want %q", got, want)
	}
	if _, err := os.Stat(target); !os.IsNotExist(err) {
		t.Fatalf("unapply kept target: %v", err)
	}
	if !strings.Contains(string(mustRead(t, logPath)), "uninstall widget") {
		t.Fatalf("unapply did not uninstall package:\n%s", string(mustRead(t, logPath)))
	}
	assertHookRecords(t, root, map[string]bool{
		"pre_uninstall":  true,
		"post_uninstall": true,
	})
}

func TestHookFailureIsRecordedInState(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell hook test")
	}
	root := t.TempDir()
	appYAML := `- name: app
  hooks:
    pre_install:
      - run: exit 7
        continue_on_error: true
`
	root = createRepo(t, root, appYAML, "", "")
	if code, _, stderr := runCLI(root, "", "apply", "-f", ".dotkit/hosts/test.yaml", "--yes"); code != 0 {
		t.Fatalf("apply with continue_on_error failed: %s", stderr)
	}
	assertHookRecords(t, root, map[string]bool{
		"pre_install": false,
	})
}

func assertHookRecords(t *testing.T, root string, expected map[string]bool) {
	t.Helper()
	store, err := state.Open(filepath.Join(root, ".dotkit", ".state"))
	if err != nil {
		t.Fatalf("open state: %v", err)
	}
	for phase, succeeded := range expected {
		found := false
		for _, record := range store.Data.Hooks {
			if record.App != "app" || record.Phase != phase {
				continue
			}
			found = true
			if record.Succeeded != succeeded {
				t.Fatalf("hook %s succeeded = %v, want %v: %#v", phase, record.Succeeded, succeeded, record)
			}
			if record.ExecutedAt == "" || record.Run == "" {
				t.Fatalf("hook %s record is incomplete: %#v", phase, record)
			}
			if succeeded && record.Error != "" {
				t.Fatalf("successful hook %s recorded error %q", phase, record.Error)
			}
			if !succeeded && record.Error == "" {
				t.Fatalf("failed hook %s did not record an error", phase)
			}
		}
		if !found {
			t.Fatalf("state has no record for hook %s: %#v", phase, store.Data.Hooks)
		}
	}
}

func TestApplySkipFlagsKeepPackageAndConfigPhasesIndependent(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX package manager script")
	}
	root := t.TempDir()
	target := filepath.Join(t.TempDir(), "config")
	source := filepath.Join(root, ".configs", "app", "config")
	writeTestFile(t, source, "managed", 0o644)
	appYAML := fmt.Sprintf(`- name: app
  packages:
    - testmgr: widget
  config:
    - source: .configs/app/config
      targets:
        linux: %q
`, target)
	root = createRepo(t, root, appYAML, "", "")
	logPath := filepath.Join(t.TempDir(), "packages.log")
	markerPath := filepath.Join(t.TempDir(), "installed.marker")
	script := writePackageManagerScript(t, logPath, markerPath)
	t.Setenv("DOTKIT_PACKAGE_LOG", logPath)
	writePackageConfig(t, root, script, false)

	if code, _, stderr := runCLI(
		root,
		"",
		"apply",
		"-f",
		".dotkit/hosts/test.yaml",
		"--skip-packages",
		"--yes",
	); code != 0 {
		t.Fatalf("config-only apply failed: %s", stderr)
	}
	assertFileContent(t, target, "managed")
	if data, err := os.ReadFile(logPath); err == nil && strings.Contains(string(data), "install widget") {
		t.Fatalf("config-only apply installed a package:\n%s", data)
	}

	if err := os.Remove(target); err != nil {
		t.Fatal(err)
	}
	if code, _, stderr := runCLI(
		root,
		"",
		"apply",
		"-f",
		".dotkit/hosts/test.yaml",
		"--skip-config",
		"--yes",
	); code != 0 {
		t.Fatalf("package-only apply failed: %s", stderr)
	}
	if _, err := os.Stat(target); !os.IsNotExist(err) {
		t.Fatalf("package-only apply deployed config: %v", err)
	}
	if count := strings.Count(string(mustRead(t, logPath)), "install widget"); count != 1 {
		t.Fatalf("install count = %d, want 1", count)
	}
	if code, _, stderr := runCLI(
		root,
		"",
		"apply",
		"--skip-packages",
		"--skip-config",
	); code == 0 || !strings.Contains(stderr, "cannot be used together") {
		t.Fatalf("conflicting skip flags = %d, stderr %q", code, stderr)
	}
}

func TestUnapplySkipFlagsKeepPackageAndConfigPhasesIndependent(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX package manager script")
	}
	root := t.TempDir()
	target := filepath.Join(t.TempDir(), "config")
	source := filepath.Join(root, ".configs", "app", "config")
	writeTestFile(t, source, "managed", 0o644)
	appYAML := fmt.Sprintf(`- name: app
  packages:
    - testmgr: widget
  config:
    - source: .configs/app/config
      targets:
        linux: %q
`, target)
	root = createRepo(t, root, appYAML, "", "")
	logPath := filepath.Join(t.TempDir(), "packages.log")
	markerPath := filepath.Join(t.TempDir(), "installed.marker")
	script := writePackageManagerScript(t, logPath, markerPath)
	t.Setenv("DOTKIT_PACKAGE_LOG", logPath)
	writePackageConfig(t, root, script, false)
	if code, _, stderr := runCLI(root, "", "apply", "-f", ".dotkit/hosts/test.yaml", "--yes"); code != 0 {
		t.Fatalf("apply failed: %s", stderr)
	}

	if code, _, stderr := runCLI(
		root,
		"",
		"unapply",
		"-f",
		".dotkit/hosts/test.yaml",
		"--skip-packages",
		"--yes",
	); code != 0 {
		t.Fatalf("config-only unapply failed: %s", stderr)
	}
	if _, err := os.Stat(target); !os.IsNotExist(err) {
		t.Fatalf("config-only unapply kept target: %v", err)
	}
	if strings.Contains(string(mustRead(t, logPath)), "uninstall widget") {
		t.Fatal("config-only unapply removed package")
	}

	if code, _, stderr := runCLI(
		root,
		"",
		"unapply",
		"-f",
		".dotkit/hosts/test.yaml",
		"--skip-config",
		"--yes",
	); code != 0 {
		t.Fatalf("package-only unapply failed: %s", stderr)
	}
	if !strings.Contains(string(mustRead(t, logPath)), "uninstall widget") {
		t.Fatal("package-only unapply did not remove package")
	}
}

func TestApplyEncryptedSourceDoesNotRewriteRepository(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell encryption adapter")
	}
	root := t.TempDir()
	script := writeEncryptionScript(t)
	targetRoot := filepath.Join(t.TempDir(), "themes")
	appYAML := fmt.Sprintf(`- name: app
  config:
    - source: .configs/app/themes
      permissions: "0644"
      exclude:
        - secret
      targets:
        linux: %q
    - source: .configs/app/themes/secret
      encrypt: true
      permissions: "0751"
      targets:
        linux: %q
`, targetRoot, filepath.Join(targetRoot, "secret"))
	root = createRepo(t, root, appYAML, "", script)
	public := filepath.Join(root, ".configs", "app", "themes", "public")
	source := filepath.Join(root, ".configs", "app", "themes", "secret")
	writeTestFile(t, public, "public", 0o644)
	writeTestFile(t, source, "CIPHER:\nsecret", 0o751)
	code, _, stderr := runCLI(root, "", "apply", "-f", ".dotkit/hosts/test.yaml", "--yes")
	if code != 0 {
		t.Fatalf("apply failed: %s", stderr)
	}
	assertFileContent(t, filepath.Join(targetRoot, "public"), "public")
	assertFileContent(t, filepath.Join(targetRoot, "secret"), "secret")
	assertFileContent(t, source, "CIPHER:\nsecret")
	assertFileMode(t, filepath.Join(targetRoot, "secret"), 0o751)

	code, stdout, stderr := runCLI(
		root,
		"",
		"apply",
		"-f",
		".dotkit/hosts/test.yaml",
		"--dry-run",
	)
	if code != 0 {
		t.Fatalf("second apply dry-run failed: %s", stderr)
	}
	if !strings.Contains(stdout, "No operations to run") {
		t.Fatalf("second apply was not satisfied:\n%s", stdout)
	}
}

func TestEditEncryptedFileTransformsInPlace(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX editor and encryption script")
	}
	root := t.TempDir()
	script := writeEncryptionScript(t)
	appYAML := `- name: app
  config:
    - source: .configs/app/secret
      encrypt: true
      targets:
        linux: /tmp/edit-target
`
	root = createRepo(t, root, appYAML, "", script)
	source := filepath.Join(root, ".configs", "app", "secret")
	writeTestFile(t, source, "CIPHER:\nold", 0o751)
	editor := filepath.Join(t.TempDir(), "editor.sh")
	if err := os.WriteFile(editor, []byte("#!/bin/sh\nprintf 'edited' >> \"$1\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("EDITOR", editor)
	t.Setenv("VISUAL", "")
	code, _, stderr := runCLI(root, "", "edit", source)
	if code != 0 {
		t.Fatalf("edit failed: %s", stderr)
	}
	assertFileContent(t, source, "CIPHER:\noldedited")
	assertFileMode(t, source, 0o751)
	if _, err := os.Stat(source + ".dec"); !os.IsNotExist(err) {
		t.Fatalf("edit left plaintext sidecar behind: %v", err)
	}
}

func TestEditEncryptedFileUsesPrivateCopyAndCleansUp(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX editor and encryption script")
	}
	root := t.TempDir()
	script := writeEncryptionScript(t)
	appYAML := `- name: app
  config:
    - source: .configs/app/secret
      encrypt: true
      targets:
        linux: /tmp/edit-target
`
	root = createRepo(t, root, appYAML, "", script)
	source := filepath.Join(root, ".configs", "app", "secret")
	writeTestFile(t, source, "CIPHER:\nold", 0o751)
	logPath := filepath.Join(t.TempDir(), "editor-path.log")
	editor := filepath.Join(t.TempDir(), "editor.sh")
	editorData := fmt.Sprintf(`#!/bin/sh
set -eu
printf '%%s\n' "$1" > %q
[ "$1" != %q ] || exit 21
[ "$(head -n 1 "$1")" != "CIPHER:" ] || exit 22
printf 'edited' >> "$1"
`, logPath, source)
	if err := os.WriteFile(editor, []byte(editorData), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("EDITOR", editor)
	t.Setenv("VISUAL", "")
	code, _, stderr := runCLI(root, "", "edit", source)
	if code != 0 {
		t.Fatalf("edit failed: %s", stderr)
	}
	assertFileContent(t, source, "CIPHER:\noldedited")
	assertFileMode(t, source, 0o751)
	plainPath := strings.TrimSpace(string(mustRead(t, logPath)))
	if filepath.Clean(plainPath) == filepath.Clean(source) {
		t.Fatalf("editor opened repository ciphertext directly: %s", plainPath)
	}
	if _, err := os.Stat(plainPath); !os.IsNotExist(err) {
		t.Fatalf("temporary plaintext file remains: %v", err)
	}
	if _, err := os.Stat(filepath.Dir(plainPath)); !os.IsNotExist(err) {
		t.Fatalf("temporary plaintext directory remains: %v", err)
	}
}

func TestEditEncryptedFileKeepsCiphertextWhenEditorFails(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX editor and encryption script")
	}
	root := t.TempDir()
	script := writeEncryptionScript(t)
	appYAML := `- name: app
  config:
    - source: .configs/app/secret
      encrypt: true
      targets:
        linux: /tmp/edit-target
`
	root = createRepo(t, root, appYAML, "", script)
	source := filepath.Join(root, ".configs", "app", "secret")
	writeTestFile(t, source, "CIPHER:\nold", 0o751)
	logPath := filepath.Join(t.TempDir(), "editor-path.log")
	editor := filepath.Join(t.TempDir(), "editor.sh")
	editorData := fmt.Sprintf(`#!/bin/sh
set -eu
printf '%%s\n' "$1" > %q
printf 'changed' >> "$1"
exit 1
`, logPath)
	if err := os.WriteFile(editor, []byte(editorData), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("EDITOR", editor)
	t.Setenv("VISUAL", "")
	code, _, stderr := runCLI(root, "", "edit", source)
	if code == 0 {
		t.Fatal("edit unexpectedly succeeded after editor failure")
	}
	if !strings.Contains(stderr, "editor failed") {
		t.Fatalf("edit error = %q, want editor failure", stderr)
	}
	assertFileContent(t, source, "CIPHER:\nold")
	assertFileMode(t, source, 0o751)
	plainPath := strings.TrimSpace(string(mustRead(t, logPath)))
	if _, err := os.Stat(plainPath); !os.IsNotExist(err) {
		t.Fatalf("temporary plaintext file remains after editor failure: %v", err)
	}
	if _, err := os.Stat(filepath.Dir(plainPath)); !os.IsNotExist(err) {
		t.Fatalf("temporary plaintext directory remains after editor failure: %v", err)
	}
}

func TestInitCreatesUsableRepository(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	root := filepath.Join(t.TempDir(), "dotfiles")
	input := "1\nalice\ndarwin\nmacos\nmacbook\narm64\nalice-macbook\n"
	app := newTestApp(root, input)
	var stdout, stderr bytes.Buffer
	app.Stdout = &stdout
	app.Stderr = &stderr
	if code := app.Run([]string{"init", "--dir", root}); code != 0 {
		t.Fatalf("init failed: %s", stderr.String())
	}
	cfg, err := config.Load(root)
	if err != nil {
		t.Fatalf("Load initialized config: %v", err)
	}
	if cfg.Encryption.MagicHeader != "age-encryption.org/v1" {
		t.Fatalf("magic header = %q", cfg.Encryption.MagicHeader)
	}
	if cfg.Encryption.Session == nil ||
		cfg.Encryption.SessionEnvName() != "BW_SESSION" ||
		cfg.Encryption.SessionInteractive() ||
		strings.Join(cfg.Encryption.SessionCommand(), " ") != "./.dotkit/hooks/encryption/bw-keychain.sh" {
		t.Fatalf("encryption session = %#v", cfg.Encryption.Session)
	}
	configData := string(mustRead(t, filepath.Join(root, ".dotkit", "config.yaml")))
	if cfg.Hooks.Defaults.Interactive {
		t.Fatal("initialized hook defaults enabled interactive mode")
	}
	for _, want := range []string{
		"# interactive: true",
		"# command:",
		"#   - bw",
		"#   - unlock",
		"#   - --raw",
	} {
		if !strings.Contains(configData, want) {
			t.Fatalf("initialized config is missing %q", want)
		}
	}
	for manager, want := range map[string]string{
		"brew":   "brew list --versions neovim",
		"pacman": "pacman -Q neovim",
		"scoop":  "scoop info neovim",
		"npm":    "npm list -g --depth=0 neovim",
	} {
		command := cfg.PackageManagers.Managers[manager].Commands["installed"]
		expanded := strings.ReplaceAll(strings.Join(command, " "), "$executable", manager)
		expanded = strings.ReplaceAll(expanded, "$package", "neovim")
		if expanded != want {
			t.Fatalf("%s installed command = %q, want %q", manager, expanded, want)
		}
	}
	global, err := config.LoadGlobal()
	if err != nil {
		t.Fatalf("LoadGlobal after init: %v", err)
	}
	if global.Workdir != root {
		t.Fatalf("global workdir = %q, want %q", global.Workdir, root)
	}
	if global.Host != "alice-macbook" {
		t.Fatalf("global host = %q, want alice-macbook", global.Host)
	}
	hosts, err := config.LoadHosts(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if len(hosts) != 1 || hosts[0].Name != "alice-macbook" {
		t.Fatalf("hosts = %#v", hosts)
	}
	gitignore := string(mustRead(t, filepath.Join(root, ".gitignore")))
	if !strings.Contains(gitignore, ".dotkit/.state/") {
		t.Fatalf("unexpected .gitignore:\n%s", gitignore)
	}
	ageScript := filepath.Join(root, ".dotkit", "hooks", "encryption", "age.sh")
	ageData := string(mustRead(t, ageScript))
	if !strings.Contains(ageData, "DOTKIT_AGE_PUBLIC_KEY") ||
		!strings.Contains(ageData, "DOTKIT_AGE_PRIVATE_KEY") ||
		!strings.Contains(ageData, "bw get item") {
		t.Fatalf("initialized age.sh is incomplete:\n%s", ageData)
	}
	if strings.Contains(ageData, "bw unlock") {
		t.Fatalf("initialized age.sh still unlocks Bitwarden itself:\n%s", ageData)
	}
	if runtime.GOOS != "windows" {
		assertFileMode(t, ageScript, 0o755)
	}
	bwKeychain := filepath.Join(root, ".dotkit", "hooks", "encryption", "bw-keychain.sh")
	bwKeychainData := string(mustRead(t, bwKeychain))
	if !strings.Contains(bwKeychainData, "find-generic-password") ||
		!strings.Contains(bwKeychainData, "--passwordfile") ||
		!strings.Contains(bwKeychainData, "bw-duriantouch") {
		t.Fatalf("initialized bw-keychain.sh is incomplete:\n%s", bwKeychainData)
	}
	if runtime.GOOS != "windows" {
		assertFileMode(t, bwKeychain, 0o755)
	}
	if _, err := os.Stat(filepath.Join(root, ".git")); err != nil {
		t.Fatalf(".git was not initialized: %v", err)
	}
}

func createRepo(t *testing.T, root, appYAML, hostYAML, encryptionScript string) string {
	t.Helper()
	for _, dir := range []string{
		filepath.Join(root, ".dotkit", "applications"),
		filepath.Join(root, ".dotkit", "hosts"),
		filepath.Join(root, ".dotkit", "hooks"),
		filepath.Join(root, ".configs"),
	} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	encryption := ""
	if encryptionScript != "" {
		encryption = fmt.Sprintf(`encryption:
  magic_header: "CIPHER:"
  run:
    - %q
    - "{action}"
    - "{file}"
  timeout: 10s
`, encryptionScript)
	}
	configYAML := fmt.Sprintf(`project:
  applications_dir: .dotkit/applications
  hosts_dir: .dotkit/hosts
  hooks_dir: .dotkit/hooks
  state_dir: .dotkit/.state
package_managers:
  strategy: priority
  platforms:
    linux: [brew]
  managers: {}
config:
  backup_existing: true
  overwrite: true
  backup_suffix: ".dotkit.bak"
%s`, encryption)
	if err := os.WriteFile(filepath.Join(root, ".dotkit", "config.yaml"), []byte(configYAML), 0o644); err != nil {
		t.Fatal(err)
	}
	if appYAML != "" {
		if err := os.WriteFile(
			filepath.Join(root, ".dotkit", "applications", "app.yaml"),
			[]byte(appYAML),
			0o644,
		); err != nil {
			t.Fatal(err)
		}
	}
	if hostYAML == "" {
		hostYAML = `- name: test
  when:
    os: [linux]
  applications:
    include: [app]
`
	}
	if err := os.WriteFile(
		filepath.Join(root, ".dotkit", "hosts", "test.yaml"),
		[]byte(hostYAML),
		0o644,
	); err != nil {
		t.Fatal(err)
	}
	return root
}

func runCLI(root, stdin string, args ...string) (int, string, string) {
	if err := config.WriteGlobal(root); err != nil {
		return 1, "", err.Error()
	}
	app := newTestApp(root, stdin)
	var stdout, stderr bytes.Buffer
	app.Stdout = &stdout
	app.Stderr = &stderr
	code := app.Run(args)
	return code, stdout.String(), stderr.String()
}

func newTestApp(workDir, stdin string) *App {
	return &App{
		Stdin:    strings.NewReader(stdin),
		WorkDir:  workDir,
		Platform: "linux",
		Facts: map[string]string{
			"os":       "linux",
			"arch":     "amd64",
			"user":     "test",
			"hostname": "test",
			"distro":   "linux",
		},
		prompter: newScriptedPrompt(stdin),
	}
}

func writeTestFile(t *testing.T, path, content string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), mode); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
}

func mustRead(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func assertFileContent(t *testing.T, path, want string) {
	t.Helper()
	if got := string(mustRead(t, path)); got != want {
		t.Fatalf("%s = %q, want %q", path, got, want)
	}
}

func assertFileMode(t *testing.T, path string, want os.FileMode) {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != want {
		t.Fatalf("%s mode = %04o, want %04o", path, info.Mode().Perm(), want)
	}
}

func hostApplicationCount(t *testing.T, root, hostName, appName string) int {
	t.Helper()
	cfg, err := config.Load(root)
	if err != nil {
		t.Fatal(err)
	}
	hosts, err := config.LoadHosts(cfg)
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, host := range hosts {
		if host.Name != hostName {
			continue
		}
		for _, included := range host.Applications.Include {
			if included == appName {
				count++
			}
		}
	}
	return count
}

func directoryContains(t *testing.T, root, content string) bool {
	t.Helper()
	found := false
	_ = filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() {
			return nil
		}
		data, readErr := os.ReadFile(path)
		if readErr == nil && string(data) == content {
			found = true
		}
		return nil
	})
	return found
}

func writeEncryptionScript(t *testing.T) string {
	t.Helper()
	script := filepath.Join(t.TempDir(), "crypto.sh")
	data := `#!/bin/sh
set -eu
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
`
	if err := os.WriteFile(script, []byte(data), 0o755); err != nil {
		t.Fatal(err)
	}
	return script
}

func writePackageManagerScript(t *testing.T, logPath, markerPath string) string {
	t.Helper()
	script := filepath.Join(t.TempDir(), "pkgmgr.sh")
	data := fmt.Sprintf(`#!/bin/sh
printf '%%s\n' "$*" >> %q
case "$1" in
  check)
    [ -f %q ] && exit 0
    exit 1
    ;;
  install)
    touch %q
    ;;
esac
exit 0
`, logPath, markerPath, markerPath)
	if err := os.WriteFile(script, []byte(data), 0o755); err != nil {
		t.Fatal(err)
	}
	return script
}

func writePackageConfig(t *testing.T, root, script string, withoutInstalledCheck bool) {
	t.Helper()
	installed := `        installed: ["$executable", "check", "$package"]
`
	if withoutInstalledCheck {
		installed = ""
	}
	data := fmt.Sprintf(`project:
  applications_dir: .dotkit/applications
  hosts_dir: .dotkit/hosts
  hooks_dir: .dotkit/hooks
  state_dir: .dotkit/.state
package_managers:
  strategy: priority
  platforms:
    linux: [testmgr]
  managers:
    testmgr:
      executable: %q
      commands:
%s        install: [install, "$package", "$args"]
        uninstall: [uninstall, "$package"]
        update: [update]
        upgrade: [upgrade]
config:
  backup_existing: true
  overwrite: true
  backup_suffix: ".dotkit.bak"
`, script, installed)
	if err := os.WriteFile(filepath.Join(root, ".dotkit", "config.yaml"), []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
}
