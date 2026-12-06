package main

import (
	"context"
	"os"
	"strings"
	"testing"
)

func TestCopilotSearchSourcePreservesStatement(t *testing.T) {
	for _, c := range []Candidate{
		{[]int64{1, 2}, []int64{1, 2, 0}},
		{[]int64{0, 1}, []int64{0, 0, 1}},
	} {
		source, _, err := leanSource(c)
		if err != nil {
			t.Fatal(err)
		}
		statement, _, _ := strings.Cut(source, " := by\n")
		want := "import LeanCopilot\n" + statement + " := by\n  search_proof\n"
		if got := searchSource(source); got != want {
			t.Fatalf("unexpected source: %s", got)
		}
	}
}

func TestCopilotFailureRetainsBothAttempts(t *testing.T) {
	p := leanProver{lake: "nonexistent-copilot-fixture", project: t.TempDir(), search: true}
	r := p.check(context.Background(), Candidate{[]int64{1}, []int64{1}})
	if r.Status != "error" || r.Backend != "Mathlib" || r.Search == nil || r.Search.Status != "error" || r.Search.SourceSHA256 == "" {
		t.Fatalf("unexpected result: %+v", r)
	}
}

func TestCopilotIntegration(t *testing.T) {
	project := os.Getenv("MATH_DISCOVERY_COPILOT_PROJECT")
	if project == "" {
		t.Skip("set MATH_DISCOVERY_COPILOT_PROJECT to the prepared project")
	}
	p, err := openLeanProver(project)
	if err != nil {
		t.Fatal(err)
	}
	if err := p.enableSearch(); err != nil {
		t.Fatal(err)
	}
	r := p.check(context.Background(), Candidate{[]int64{1, 2}, []int64{1, 2, 0}})
	if r.Status != "proved" || r.Backend != "LeanCopilot/ReProver" {
		t.Fatalf("AI proof search did not complete: %+v", r)
	}
}
