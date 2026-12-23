package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAddHostApplicationUpdatesIncludeAndIsIdempotent(t *testing.T) {
	file := filepath.Join(t.TempDir(), "macbook.yaml")
	data := `# keep this file comment
- name: macbook
  when:
    os: [darwin]
  applications:
    selector:
      groups: [common]
    include:
      - vscode
`
	if err := os.WriteFile(file, []byte(data), 0o640); err != nil {
		t.Fatal(err)
	}
	changed, err := AddHostApplication(file, "macbook", "ghostty")
	if err != nil {
		t.Fatal(err)
	}
	if !changed {
		t.Fatal("first update did not change host file")
	}
	updated, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	content := string(updated)
	if !strings.Contains(content, "keep this file comment") ||
		!strings.Contains(content, "- ghostty") {
		t.Fatalf("host update lost content:\n%s", content)
	}
	info, err := os.Stat(file)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o640 {
		t.Fatalf("mode = %04o, want 0640", info.Mode().Perm())
	}

	changed, err = AddHostApplication(file, "macbook", "ghostty")
	if err != nil {
		t.Fatal(err)
	}
	if changed {
		t.Fatal("repeated update changed host file")
	}
	repeated, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if string(repeated) != content {
		t.Fatal("repeated update changed file contents")
	}
}

func TestAddHostApplicationCreatesIncludedApplicationFields(t *testing.T) {
	file := filepath.Join(t.TempDir(), "host.yaml")
	data := `- name: host
  when:
    os: [linux]
`
	if err := os.WriteFile(file, []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
	changed, err := AddHostApplication(file, "host", "tool")
	if err != nil {
		t.Fatal(err)
	}
	if !changed {
		t.Fatal("host update was not applied")
	}
	content, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(content), "applications:") ||
		!strings.Contains(string(content), "- tool") {
		t.Fatalf("host include was not created:\n%s", content)
	}
}
