package cli

import (
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

func TestListFileUnionsMultipleHosts(t *testing.T) {
	root := t.TempDir()
	targetRoot := t.TempDir()
	alphaFileTarget := filepath.Join(targetRoot, "alpha", "file")
	alphaTreeTarget := filepath.Join(targetRoot, "alpha", "tree")
	alphaTemplateTarget := filepath.Join(targetRoot, "alpha", "template")
	betaSpaceTarget := filepath.Join(targetRoot, "beta", "with space")
	appYAML := fmt.Sprintf(`- name: alpha
  config:
    - source: .configs/alpha/file
      targets:
        linux: %q
        darwin: /tmp/unused-darwin-alpha
    - source: .configs/alpha/tree
      exclude:
        - ignored.txt
        - private
      targets:
        linux: %q
    - source: .configs/alpha/template.tmpl
      targets:
        linux: %q
- name: beta
  config:
    - source: .configs/beta/with space
      targets:
        linux: %q
    - source: .configs/beta/darwin-only
      targets:
        darwin: /tmp/unused-darwin-beta
- name: unused
  config:
    - source: .configs/unused/file
      targets:
        linux: /tmp/unused
`, alphaFileTarget, alphaTreeTarget, alphaTemplateTarget, betaSpaceTarget)
	root = createRepo(t, root, appYAML, "", "")
	writeTestFile(t, filepath.Join(root, ".configs", "alpha", "file"), "alpha", 0o644)
	writeTestFile(t, filepath.Join(root, ".configs", "alpha", "template.tmpl"), "template", 0o644)
	writeTestFile(t, filepath.Join(root, ".configs", "alpha", "tree", "plain"), "plain", 0o644)
	writeTestFile(t, filepath.Join(root, ".configs", "alpha", "tree", "space name"), "space", 0o644)
	writeTestFile(t, filepath.Join(root, ".configs", "alpha", "tree", "nested", "colors.tmpl"), "colors", 0o644)
	writeTestFile(t, filepath.Join(root, ".configs", "alpha", "tree", "ignored.txt"), "ignored", 0o644)
	writeTestFile(t, filepath.Join(root, ".configs", "alpha", "tree", "private", "secret"), "private", 0o644)
	writeTestFile(t, filepath.Join(root, ".configs", "beta", "with space"), "beta", 0o644)
	writeTestFile(t, filepath.Join(root, ".configs", "beta", "darwin-only"), "darwin", 0o644)
	writeTestFile(t, filepath.Join(root, ".configs", "unused", "file"), "unused", 0o644)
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

	code, stdout, stderr := runCLI(
		root,
		"",
		"list-file",
		"-f", hostA,
		"-f", hostB,
	)
	if code != 0 {
		t.Fatalf("list-file failed: %s", stderr)
	}
	expected := []string{
		alphaFileTarget,
		filepath.Join(alphaTreeTarget, "nested", "colors"),
		filepath.Join(alphaTreeTarget, "plain"),
		filepath.Join(alphaTreeTarget, "space name"),
		alphaTemplateTarget,
		betaSpaceTarget,
	}
	sort.Strings(expected)
	want := strings.Join(expected, "\n") + "\n"
	if stdout != want {
		t.Fatalf("list-file output:\n%s\nwant:\n%s", stdout, want)
	}
}

func TestListFileUsesMatchingHostWithoutFlags(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(t.TempDir(), "tool.conf")
	appYAML := fmt.Sprintf(`- name: app
  config:
    - source: .configs/app/tool.conf
      targets:
        linux: %q
    - source: .configs/app/darwin.conf
      targets:
        darwin: /tmp/darwin-only
`, target)
	root = createRepo(t, root, appYAML, "", "")
	writeTestFile(t, filepath.Join(root, ".configs", "app", "tool.conf"), "linux", 0o644)
	writeTestFile(t, filepath.Join(root, ".configs", "app", "darwin.conf"), "darwin", 0o644)

	code, stdout, stderr := runCLI(root, "", "list-file")
	if code != 0 {
		t.Fatalf("list-file failed: %s", stderr)
	}
	if stdout != target+"\n" {
		t.Fatalf("list-file output = %q, want %q", stdout, target+"\n")
	}
}

func TestListFileReportsMissingSource(t *testing.T) {
	root := t.TempDir()
	missing := filepath.Join(root, ".configs", "app", "missing")
	appYAML := fmt.Sprintf(`- name: app
  config:
    - source: .configs/app/missing
      targets:
        linux: /tmp/missing-target
`)
	root = createRepo(t, root, appYAML, "", "")

	code, _, stderr := runCLI(root, "", "list-file", "-f", ".dotkit/hosts/test.yaml")
	if code == 0 {
		t.Fatal("list-file succeeded with a missing source")
	}
	for _, expected := range []string{"application app", missing} {
		if !strings.Contains(stderr, expected) {
			t.Fatalf("list-file error missing %q: %s", expected, stderr)
		}
	}
}
