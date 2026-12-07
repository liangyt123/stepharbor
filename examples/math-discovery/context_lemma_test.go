package main

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/liangyt123/stepharbor/plugins/lean"
	"github.com/liangyt123/stepharbor/src/dag"
)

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
				r.SemanticGoal = &lean.ClosedGoal{Statement: "∀ n : Nat, n + 1 > n", LocalCount: 1}
			}
			return r, nil
		}
		exerciseContextProof(t, check, nil)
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
		exerciseContextProof(t, verify(project, false), project)
	})
}
func exerciseContextProof(t *testing.T, check verifier, project *lean.Project) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	c := Config{Statement: "∀ n : Nat, n + 1 > n", Workers: 1}
	if err := c.prepareParallel(); err != nil {
		t.Fatal(err)
	}
	tools := mathTools{config: c, check: check, project: project}
	run := func(p MathProofInput, parents ...MathResult) (MathResult, error) {
		nodes := make([]dag.Parent[MathResult], len(parents))
		for i, value := range parents {
			nodes[i].Value = value
		}
		return tools.execute(ctx, MathJob{Operation: "prove", Proof: &p}, nodes...)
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
	without := *pending.Proof
	without.SemanticGoal = nil
	bad.Proof = &without
	if _, err := run(MathProofInput{Path: "intro/omega", LocalGoal: true}, bad); err == nil {
		t.Fatal("diagnostic-only goal accepted")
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
