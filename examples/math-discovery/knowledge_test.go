package main

import (
	"strings"
	"testing"
)

func TestRetrieve(t *testing.T) {
	hits := retrieve("duplicate normalization zero", 1)
	if len(hits) != 1 || hits[0].ID != "zero-padding" {
		t.Fatalf("unexpected hits: %+v", hits)
	}
	if len(retrieve("unrelated", 3)) != 0 || len(retrieve("polynomial", 0)) != 0 {
		t.Fatal("unexpected hits for empty retrieval")
	}
}

func TestReferenceContext(t *testing.T) {
	context := referenceContext(State{Duplicates: 2})
	if !strings.Contains(context, "Reference coefficients:") || !strings.Contains(context, "Reference zero-padding:") {
		t.Fatalf("missing references: %s", context)
	}
}
