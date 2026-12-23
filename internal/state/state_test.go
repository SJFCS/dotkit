package state

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestOwnerHelpersArePureAndDeterministic(t *testing.T) {
	owners := []string{"zebra", "alpha"}
	if filtered := RemoveOwner(owners, "alpha"); !reflect.DeepEqual(filtered, []string{"zebra"}) {
		t.Fatalf("filtered owners = %v", filtered)
	}
	if !reflect.DeepEqual(owners, []string{"zebra", "alpha"}) {
		t.Fatalf("RemoveOwner mutated input: %v", owners)
	}
	if !HasOwner(owners, "alpha") || HasOwner(owners, "missing") || HasOwner(owners, "") {
		t.Fatalf("HasOwner returned an unexpected result for %v", owners)
	}
	added := AddOwner(owners, "middle")
	if !reflect.DeepEqual(added, []string{"alpha", "middle", "zebra"}) {
		t.Fatalf("AddOwner result = %v", added)
	}
	if again := AddOwner(added, "middle"); !reflect.DeepEqual(again, added) {
		t.Fatalf("AddOwner duplicated owner: %v", again)
	}
}

func TestOpenIgnoresLegacyDeploymentMode(t *testing.T) {
	dir := t.TempDir()
	data := []byte(`version: 1
files:
  /tmp/target:
    source: /repo/source
    app: app
    rule: app:0:/repo/source:/tmp/target:copy
    mode: copy
    digest: old
    updated_at: now
`)
	if err := os.WriteFile(filepath.Join(dir, "state.yaml"), data, 0o600); err != nil {
		t.Fatal(err)
	}
	store, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	record := store.Data.Files["/tmp/target"]
	if record == nil || record.Source != "/repo/source" || record.Digest != "old" {
		t.Fatalf("legacy state record = %#v", record)
	}
}
