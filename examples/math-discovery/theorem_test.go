package main

import (
	"context"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestTheoremSourceBoundary(t *testing.T) {
	for _, s := range []string{"True := by sorry", "True\naxiom evil : False", "True /- comment -/", "by exact True", "True; run_tac", "sorryAx True true"} {
		if _, err := proofSource(s, "ring"); err == nil {
			t.Fatalf("unsafe statement accepted: %q", s)
		}
	}
	if _, err := proofSource("True", "run_tac"); err == nil {
		t.Fatal("unknown recipe accepted")
	}
	statement := "∀ x : ℤ, x + 0 = x"
	s, err := proofSource(statement, "intro_simp")
	if err != nil || !strings.Contains(s, "theorem research_goal : ("+statement+")") || !strings.Contains(s, "intros; simp") {
		t.Fatalf("source=%s err=%v", s, err)
	}
}

func TestTheoremDAGOfflineBudgetResume(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	db := filepath.Join(t.TempDir(), "theorem.db")
	run := func(resume bool) (TheoremReport, error) {
		return executeTheorem(ctx, db, "theorem", "fixture", "∀ x : ℤ, x + 0 = x", 3, 4, true, resume, nil)
	}
	first, err := run(false)
	if err != nil {
		t.Fatal(err)
	}
	if first.ProofStatus != "unproved" || len(first.Attempts) != 4 || len(first.GraphNodes) != 8 {
		t.Fatalf("unexpected report: %+v", first)
	}
	if !reflect.DeepEqual(first.GraphNodes[4].DependsOn, []string{"r01-plan", "r01-proof-1", "r01-proof-2", "r01-proof-3"}) {
		t.Fatalf("unexpected join: %+v", first.GraphNodes)
	}
	restored, err := run(true)
	if err != nil || !reflect.DeepEqual(first, restored) {
		t.Fatalf("resume mismatch: %v", err)
	}
}
