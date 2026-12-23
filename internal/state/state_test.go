package state

import (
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
