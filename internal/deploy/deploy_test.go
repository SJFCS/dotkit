package deploy

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"dotkit/internal/config"
	"dotkit/internal/crypto"
	"dotkit/internal/fsutil"
	"dotkit/internal/planner"
	"dotkit/internal/state"
)

func TestDeployCopyPreservesAndOverridesPermissions(t *testing.T) {
	fixture := newFixture(t)
	source := filepath.Join(fixture.cfg.DotfileDir(), ".configs", "app", "config")
	writeFile(t, source, "managed", 0o751)

	targetPreserved := filepath.Join(fixture.root, "target-preserved")
	if err := fixture.engine.DeployRule(context.Background(), fixture.operation(
		"app", ".configs/app/config", targetPreserved, false, "",
	)); err != nil {
		t.Fatal(err)
	}
	assertMode(t, targetPreserved, 0o751)

	targetOverride := filepath.Join(fixture.root, "target-override")
	if err := fixture.engine.DeployRule(context.Background(), fixture.operation(
		"app", ".configs/app/config", targetOverride, false, "0755",
	)); err != nil {
		t.Fatal(err)
	}
	assertMode(t, targetOverride, 0o755)
}

func TestDeployTemplateHasFactsMetadataAndExplicitEnv(t *testing.T) {
	fixture := newFixture(t)
	writeAppYAML(t, fixture.cfg, "app", `- name: app
  metadata:
    tag: from-app
`)
	source := filepath.Join(fixture.cfg.DotfileDir(), ".configs", "app", "config.tmpl")
	writeFile(t, source, `os={{.Host.os}}
tag={{.Metadata.tag}}
env={{env "DOTKIT_DEPLOY_TEST"}}
`, 0o700)
	t.Setenv("DOTKIT_DEPLOY_TEST", "explicit")
	target := filepath.Join(fixture.root, "rendered")
	operation := fixture.operation("app", ".configs/app/config.tmpl", target, false, "0640")
	if err := fixture.engine.DeployRule(context.Background(), operation); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	want := "os=linux\ntag=from-app\nenv=explicit\n"
	if string(data) != want {
		t.Fatalf("rendered = %q, want %q", data, want)
	}
	assertMode(t, target, 0o640)
}

func TestDeployKeepsTemplateSyntaxInRegularFiles(t *testing.T) {
	fixture := newFixture(t)
	source := filepath.Join(fixture.cfg.DotfileDir(), ".configs", "app", "config")
	writeFile(t, source, "literal={{ .Host.os }}\n", 0o644)
	target := filepath.Join(fixture.root, "config")
	if err := fixture.engine.DeployRule(context.Background(), fixture.operation(
		"app", ".configs/app/config", target, false, "",
	)); err != nil {
		t.Fatal(err)
	}
	assertContent(t, target, "literal={{ .Host.os }}\n")
	assertContent(t, source, "literal={{ .Host.os }}\n")
}

func TestDeployReplacesExistingSymlinkWithRegularFile(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink creation may require elevated privileges on Windows")
	}
	fixture := newFixture(t)
	source := filepath.Join(fixture.cfg.DotfileDir(), ".configs", "app", "config")
	writeFile(t, source, "managed", 0o751)
	pointedTo := filepath.Join(fixture.root, "pointed-to")
	writeFile(t, pointedTo, "keep", 0o600)
	target := filepath.Join(fixture.root, "linked-target")
	if err := os.Symlink(pointedTo, target); err != nil {
		t.Fatal(err)
	}
	digest, err := fsutil.Digest(target)
	if err != nil {
		t.Fatal(err)
	}
	fixture.store.Data.Files[target] = &state.FileRecord{
		Source: source,
		App:    "app",
		Rule:   planner.RuleID("app", 0, source, target),
		Digest: digest,
		Owners: []string{"host:test"},
	}
	if err := fixture.engine.DeployRule(context.Background(), fixture.operation(
		"app", ".configs/app/config", target, false, "0644",
	)); err != nil {
		t.Fatal(err)
	}
	info, err := os.Lstat(target)
	if err != nil {
		t.Fatal(err)
	}
	if !info.Mode().IsRegular() {
		t.Fatalf("target mode = %s, want regular file", info.Mode())
	}
	assertContent(t, target, "managed")
	assertContent(t, pointedTo, "keep")
	record := fixture.store.Data.Files[target]
	if record == nil || record.Backup == "" {
		t.Fatal("existing symlink was not backed up")
	}
	backupInfo, err := os.Lstat(record.Backup)
	if err != nil {
		t.Fatal(err)
	}
	if backupInfo.Mode()&os.ModeSymlink == 0 {
		t.Fatal("backup is not the original symlink")
	}
}

func TestDeployEncryptedCopyAndTemplateLeaveRepositoryCiphertextUntouched(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX encryption script")
	}
	fixture := newFixture(t)
	source := filepath.Join(fixture.cfg.DotfileDir(), ".configs", "app", "secret")
	writeFile(t, source, "CIPHER:\nsecret", 0o751)

	copyTarget := filepath.Join(fixture.root, "secret-copy")
	if err := fixture.engine.DeployRule(context.Background(), fixture.operation(
		"app", ".configs/app/secret", copyTarget, true, "",
	)); err != nil {
		t.Fatal(err)
	}
	assertContent(t, copyTarget, "secret")
	assertMode(t, copyTarget, 0o751)

	templateSource := filepath.Join(fixture.cfg.DotfileDir(), ".configs", "app", "secret.tmpl")
	writeFile(t, templateSource, "CIPHER:\ntag={{.Host.os}}\n", 0o640)
	templateTarget := filepath.Join(fixture.root, "secret-template")
	if err := fixture.engine.DeployRule(context.Background(), fixture.operation(
		"app", ".configs/app/secret.tmpl", templateTarget, true, "",
	)); err != nil {
		t.Fatal(err)
	}
	assertContent(t, templateTarget, "tag=linux\n")
	assertMode(t, templateTarget, 0o640)
	assertContent(t, source, "CIPHER:\nsecret")
	assertContent(t, templateSource, "CIPHER:\ntag={{.Host.os}}\n")

}

func TestDeployDirectoryProcessesEveryFileWithoutNameConventions(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX encryption script")
	}
	fixture := newFixture(t)
	sourceRoot := filepath.Join(fixture.cfg.DotfileDir(), ".configs", "app")
	writeFile(t, filepath.Join(sourceRoot, "nested", "config"), "CIPHER:\nvalue", 0o640)
	writeFile(t, filepath.Join(sourceRoot, "nested", "config.dec"), "local plaintext", 0o600)
	writeFile(t, filepath.Join(sourceRoot, "bin", "tool"), "CIPHER:\ntool", 0o750)
	targetRoot := filepath.Join(fixture.root, "target-tree")
	if err := fixture.engine.DeployRule(context.Background(), fixture.operation(
		"app", ".configs/app", targetRoot, true, "",
	)); err != nil {
		t.Fatal(err)
	}
	assertContent(t, filepath.Join(targetRoot, "nested", "config"), "value")
	assertMode(t, filepath.Join(targetRoot, "nested", "config"), 0o640)
	assertContent(t, filepath.Join(targetRoot, "bin", "tool"), "tool")
	assertMode(t, filepath.Join(targetRoot, "bin", "tool"), 0o750)
	assertContent(t, filepath.Join(targetRoot, "nested", "config.dec"), "local plaintext")
	assertContent(t, filepath.Join(sourceRoot, "nested", "config"), "CIPHER:\nvalue")
}

func TestDeployDirectoryHonorsExcludes(t *testing.T) {
	fixture := newFixture(t)
	sourceRoot := filepath.Join(fixture.cfg.DotfileDir(), ".configs", "app", "themes")
	writeFile(t, filepath.Join(sourceRoot, "public"), "public", 0o644)
	writeFile(t, filepath.Join(sourceRoot, "secret"), "secret", 0o600)
	writeFile(t, filepath.Join(sourceRoot, "private", "nested"), "private", 0o600)
	targetRoot := filepath.Join(fixture.root, "themes")
	operation := fixture.operation("app", ".configs/app/themes", targetRoot, false, "")
	operation.Excludes = []string{"secret", "private"}
	if err := fixture.engine.DeployRule(context.Background(), operation); err != nil {
		t.Fatal(err)
	}
	assertContent(t, filepath.Join(targetRoot, "public"), "public")
	for _, excluded := range []string{"secret", "private"} {
		if _, err := os.Stat(filepath.Join(targetRoot, excluded)); !os.IsNotExist(err) {
			t.Fatalf("excluded path %s was deployed: %v", excluded, err)
		}
	}
}

func TestDeployDirectoryRendersTemplatesAndStripsSuffix(t *testing.T) {
	fixture := newFixture(t)
	sourceRoot := filepath.Join(fixture.cfg.DotfileDir(), ".configs", "app", "themes")
	writeFile(t, filepath.Join(sourceRoot, "colors.tmpl"), "os={{ .Host.os }}", 0o640)
	writeFile(t, filepath.Join(sourceRoot, "colors.regular"), "literal={{ .Host.os }}", 0o644)
	writeFile(t, filepath.Join(sourceRoot, "wrapped.tmpl", "value"), "plain", 0o644)
	targetRoot := filepath.Join(fixture.root, "themes")
	operation := fixture.operation("app", ".configs/app/themes", targetRoot, false, "")
	if err := fixture.engine.DeployRule(context.Background(), operation); err != nil {
		t.Fatal(err)
	}
	assertContent(t, filepath.Join(targetRoot, "colors"), "os=linux")
	assertContent(t, filepath.Join(targetRoot, "colors.regular"), "literal={{ .Host.os }}")
	assertContent(t, filepath.Join(targetRoot, "wrapped.tmpl", "value"), "plain")
	if _, err := os.Lstat(filepath.Join(targetRoot, "colors.tmpl")); !os.IsNotExist(err) {
		t.Fatalf("template suffix was not removed: %v", err)
	}
}

func TestDeployDirectoryRejectsTemplateOutputCollision(t *testing.T) {
	fixture := newFixture(t)
	sourceRoot := filepath.Join(fixture.cfg.DotfileDir(), ".configs", "app", "themes")
	writeFile(t, filepath.Join(sourceRoot, "colors"), "regular", 0o644)
	writeFile(t, filepath.Join(sourceRoot, "colors.tmpl"), "{{ .Host.os }}", 0o644)
	targetRoot := filepath.Join(fixture.root, "themes")
	err := fixture.engine.DeployRule(context.Background(), fixture.operation(
		"app", ".configs/app/themes", targetRoot, false, "",
	))
	if err == nil || !strings.Contains(err.Error(), "both deploy to colors") {
		t.Fatalf("collision error = %v", err)
	}
	if _, statErr := os.Lstat(targetRoot); !os.IsNotExist(statErr) {
		t.Fatalf("target was modified before collision validation: %v", statErr)
	}
}

func TestDeployBacksUpExistingAndUserModifiedTargets(t *testing.T) {
	fixture := newFixture(t)
	source := filepath.Join(fixture.cfg.DotfileDir(), ".configs", "app", "config")
	writeFile(t, source, "managed-one", 0o644)
	target := filepath.Join(fixture.root, "target")
	writeFile(t, target, "original", 0o600)
	operation := fixture.operation("app", ".configs/app/config", target, false, "")
	if err := fixture.engine.DeployRule(context.Background(), operation); err != nil {
		t.Fatal(err)
	}
	record := fixture.store.Data.Files[target]
	if record == nil || record.Backup == "" {
		t.Fatalf("backup not recorded: %#v", record)
	}
	assertContent(t, record.Backup, "original")

	writeFile(t, target, "user-edit", 0o644)
	writeFile(t, source, "managed-two", 0o644)
	if err := fixture.engine.DeployRule(context.Background(), operation); err != nil {
		t.Fatal(err)
	}
	record = fixture.store.Data.Files[target]
	assertContent(t, record.Backup, "user-edit")
	assertContent(t, target, "managed-two")
}

func TestDeployReportsBackupPath(t *testing.T) {
	fixture := newFixture(t)
	var output bytes.Buffer
	fixture.engine.Stdout = &output
	source := filepath.Join(fixture.cfg.DotfileDir(), ".configs", "app", "config")
	writeFile(t, source, "managed", 0o644)
	target := filepath.Join(fixture.root, "target")
	writeFile(t, target, "original", 0o644)

	if err := fixture.engine.DeployRule(context.Background(), fixture.operation(
		"app", ".configs/app/config", target, false, "",
	)); err != nil {
		t.Fatal(err)
	}
	record := fixture.store.Data.Files[target]
	if record == nil || record.Backup == "" {
		t.Fatalf("backup not recorded: %#v", record)
	}
	got := output.String()
	for _, expected := range []string{"Backed up", target, record.Backup} {
		if !strings.Contains(got, expected) {
			t.Fatalf("backup output missing %q:\n%s", expected, got)
		}
	}
}

func TestDeployRefusesDifferentSourceForOwnedTarget(t *testing.T) {
	fixture := newFixture(t)
	writeFile(t, filepath.Join(fixture.cfg.DotfileDir(), ".configs", "app", "one"), "one", 0o644)
	writeFile(t, filepath.Join(fixture.cfg.DotfileDir(), ".configs", "app", "two"), "two", 0o644)
	target := filepath.Join(fixture.root, "shared")
	if err := fixture.engine.DeployRule(context.Background(), fixture.operation(
		"app", ".configs/app/one", target, false, "",
	)); err != nil {
		t.Fatal(err)
	}
	if err := fixture.engine.DeployRule(context.Background(), fixture.operation(
		"app", ".configs/app/two", target, false, "",
	)); err == nil || !strings.Contains(err.Error(), "already owned") {
		t.Fatalf("second deploy error = %v, want shared target refusal", err)
	}
}

type fixture struct {
	root   string
	cfg    *config.Config
	store  *state.Store
	engine *Engine
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	root := t.TempDir()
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
	stateDir := filepath.Join(root, ".dotkit", ".state")
	cfg := &config.Config{
		Root: root,
		Project: config.Project{
			ApplicationsDir: filepath.Join(root, ".dotkit", "applications"),
			HostsDir:        filepath.Join(root, ".dotkit", "hosts"),
			HooksDir:        filepath.Join(root, ".dotkit", "hooks"),
			StateDir:        stateDir,
		},
		Config: config.DeploySettings{
			BackupExisting: true,
			Overwrite:      true,
			BackupSuffix:   ".dotkit.bak",
		},
		Encryption: config.EncryptionSettings{MagicHeader: "CIPHER:"},
	}
	store, err := state.Open(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	script := writeEncryptionScript(t)
	cfg.Encryption.Run = config.RunTemplate{script, "{action}", "{file}"}
	crypt := &crypto.Manager{
		Settings: config.EncryptionSettings{
			MagicHeader: "CIPHER:",
			Run:         config.RunTemplate{script, "{action}", "{file}"},
		},
		State: store,
	}
	engine := &Engine{
		Config: cfg,
		State:  store,
		Crypto: crypt,
		Facts:  map[string]string{"os": "linux", "arch": "amd64"},
	}
	return &fixture{root: root, cfg: cfg, store: store, engine: engine}
}

func (f *fixture) operation(
	app, source, target string,
	encrypt bool,
	permissions string,
) planner.Operation {
	sourceAbs := json(source)
	resolvedSource := filepath.Join(f.cfg.DotfileDir(), filepath.FromSlash(sourceAbs))
	ruleID := planner.RuleID(app, 0, resolvedSource, target)
	encryptedFiles := map[string]bool{}
	if encrypt {
		if info, err := os.Stat(resolvedSource); err == nil && info.IsDir() {
			_ = filepath.WalkDir(resolvedSource, func(path string, entry os.DirEntry, err error) error {
				if err == nil && entry.Type().IsRegular() {
					encryptedFiles[filepath.Clean(path)] = true
				}
				return nil
			})
		} else {
			encryptedFiles[filepath.Clean(resolvedSource)] = true
		}
	}
	return planner.Operation{
		ID:             planner.StableID(planner.Deploy, ruleID),
		Kind:           planner.Deploy,
		Host:           "host:test",
		App:            app,
		Source:         sourceAbs,
		Target:         target,
		Rule:           ruleID,
		Template:       config.IsTemplateFile(resolvedSource),
		EncryptedFiles: encryptedFiles,
		Permissions:    permissions,
	}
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

func writeAppYAML(t *testing.T, cfg *config.Config, name, data string) {
	t.Helper()
	path := filepath.Join(cfg.ApplicationsDir(), name+".yaml")
	if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
}

func writeFile(t *testing.T, path, content string, mode os.FileMode) {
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

func assertContent(t *testing.T, path, want string) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != want {
		t.Fatalf("%s content = %q, want %q", path, data, want)
	}
}

func assertMode(t *testing.T, path string, want os.FileMode) {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != want {
		t.Fatalf("%s mode = %04o, want %04o", path, info.Mode().Perm(), want)
	}
}

func json(value string) string {
	return strings.TrimPrefix(value, "./")
}
