package main

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"stepharbor/plugins/lean"
)

func TestContextClosureGrammar(t *testing.T) {
	g := GoalDisplay{Context: []string{"n✝ m : ℕ", "h✝ : n✝ ≤ m"}, Target: "n✝ + 1 ≤ m + 1"}
	stmt, err := closeDisplayedGoal(g)
	if err != nil || !strings.Contains(stmt, "(research_local_3 : research_local_1 ≤ research_local_2)") || strings.Contains(stmt, "✝") {
		t.Fatalf("%s %v", stmt, err)
	}
	for _, bad := range []GoalDisplay{
		{Context: []string{"x : Nat", "y : Int"}, Target: "x = x"},
		{Context: []string{"x : Nat", "h : x = x", "h : x = x"}, Target: "x = x"},
		{Context: []string{"x : Nat"}, Target: "x = z"},
		{Context: []string{"x : Nat"}, Target: "x = x := by sorry"},
		{Context: []string{"x : Nat"}, Target: "0 = 0"},
		{Context: []string{"x : Nat", "h : True"}, Target: "x = x"},
		{Context: []string{"x : Nat"}, Target: "x ^ 99 = x"},
	} {
		if _, err := closeDisplayedGoal(bad); err == nil {
			t.Fatalf("accepted %+v", bad)
		}
	}
}

func TestContextProofReplay(t *testing.T) {
	t.Run("mock", func(t *testing.T) {
		check := func(_ context.Context, c Candidate) (Receipt, error) {
			src, err := source(c)
			if err != nil {
				return Receipt{}, err
			}
			r := Receipt{Source: src, SourceSHA256: digest(src), Status: "proved"}
			if c.Path == "intro" {
				raw := "unsolved goals\nn✝ : Nat\n⊢ n✝ + 1 > n✝\n"
				r.Status, r.Display, r.GoalCount, r.Goals = "unproved", unsolved(raw), 1, displayedGoals(raw)
			}
			return r, nil
		}
		exerciseContextProof(t, check)
	})
	t.Run("real-Lean", func(t *testing.T) {
		path := os.Getenv("STEPHARBOR_LEAN_PROJECT")
		if path == "" {
			t.Skip("requires prepared Mathlib project")
		}
		project, err := lean.OpenProject(path)
		if err != nil {
			t.Fatal(err)
		}
		exerciseContextProof(t, verify(project, false))
	})
}
func exerciseContextProof(t *testing.T, check verifier) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	c := Config{Statement: "∀ n : Nat, n + 1 > n", Workers: 1}
	if err := c.prepareParallel(); err != nil {
		t.Fatal(err)
	}
	tools := mathTools{config: c, check: check}
	run := func(p MathProofInput, parents ...MathResult) (MathResult, error) {
		return tools.execute(ctx, MathJob{Operation: "prove", Proof: &p}, parents...)
	}
	pending, err := run(MathProofInput{Path: "intro"})
	if err != nil || pending.ProofStatus != "unknown" || pending.LocalLemma == "" {
		t.Fatalf("%+v %v", pending, err)
	}
	lemma, err := run(MathProofInput{Path: "intro/omega", LocalGoal: true}, pending)
	if err != nil || lemma.ProofStatus != "proved" || lemma.Statement != pending.LocalLemma {
		t.Fatalf("%+v %v", lemma, err)
	}
	result, err := run(MathProofInput{Path: "close-context"}, pending, lemma)
	if err != nil || result.ProofStatus != "proved" || result.Statement != c.Statement || !strings.Contains(result.Proof.Source, "apply research_dep_1.research_goal <;> assumption") {
		t.Fatalf("%+v %v", result, err)
	}
	bad := lemma
	bad.Statement = "False"
	if _, err := run(MathProofInput{Path: "close-context"}, pending, bad); err == nil {
		t.Fatal("wrong lemma accepted")
	}
	bad = pending
	bad.ProofPath = "simp"
	if _, err := run(MathProofInput{Path: "intro/omega", LocalGoal: true}, bad); err == nil {
		t.Fatal("wrong prefix accepted")
	}
	if _, err := run(MathProofInput{Path: "intro/omega", LocalGoal: true}); err == nil {
		t.Fatal("missing parent accepted")
	}
	if tools.standalone(MathProofInput{Path: "intro/omega", LocalGoal: true}, "prove") == nil {
		t.Fatal("standalone local goal accepted")
	}
}
