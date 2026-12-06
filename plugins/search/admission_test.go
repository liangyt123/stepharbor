package search

import "testing"

func TestKeysAdmissionDoesNotPoisonAliases(t *testing.T) {
	seen := Keys[string]{"existing": true}
	if seen.Admit("fresh", "existing") || seen["fresh"] {
		t.Fatal("rejected candidate registered an alias")
	}
	if !seen.Admit("fresh", "alias") || seen.Admit("another", "alias") || seen["another"] {
		t.Fatal("alias admission failed")
	}
	if seen.Admit() || (Keys[string](nil)).Admit("new") {
		t.Fatal("empty or uninitialized admission accepted")
	}
}
