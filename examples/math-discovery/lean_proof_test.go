package main

import (
	"context"
	"os"
	"strings"
	"testing"
)

func TestLeanSource(t *testing.T) {
	equal := Candidate{[]int64{-1, 2}, []int64{-1, 2, 0}}
	source, status, err := leanSource(equal)
	if err != nil || status != "proved" || !strings.Contains(source, "(-1 : Int)") || !strings.Contains(source, "  ring") {
		t.Fatalf("source=%s status=%s err=%v", source, status, err)
	}
	unequal := Candidate{[]int64{0, 1}, []int64{0, 0, 1}}
	source, status, err = leanSource(unequal)
	if err != nil || status != "refuted" || !strings.Contains(source, "h (2 : Int)") || !strings.Contains(source, "norm_num at hw") {
		t.Fatalf("source=%s status=%s err=%v", source, status, err)
	}
	if _, _, err := leanSource(Candidate{}); err == nil {
		t.Fatal("invalid candidate accepted")
	}
}

func TestLeanFailureIsNotProof(t *testing.T) {
	p := leanProver{lake: "nonexistent-math-discovery-lean-fixture", project: t.TempDir()}
	result := p.check(context.Background(), Candidate{[]int64{1}, []int64{1}})
	if result.Status != "error" || result.Diagnostic == "" || result.SourceSHA256 == "" {
		t.Fatalf("unexpected proof result: %+v", result)
	}
}

func TestLeanIntegration(t *testing.T) {
	project := os.Getenv("MATH_DISCOVERY_LEAN_PROJECT")
	if project == "" {
		t.Skip("set MATH_DISCOVERY_LEAN_PROJECT to a prepared Mathlib project")
	}
	p, err := openLeanProver(project)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		c    Candidate
		want string
	}{
		{Candidate{[]int64{-1, 2}, []int64{-1, 2, 0}}, "proved"},
		{Candidate{[]int64{0, 1}, []int64{0, 0, 1}}, "refuted"},
	} {
		result := p.check(context.Background(), tc.c)
		if result.Status != tc.want || result.SourceSHA256 == "" {
			t.Fatalf("unexpected proof result: %+v", result)
		}
	}
}
