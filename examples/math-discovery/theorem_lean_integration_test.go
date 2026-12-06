package main

import (
	"context"
	"os"
	"testing"
	"time"
)

func TestRecursiveCompositionRealLean(t *testing.T) {
	project := os.Getenv("MATH_DISCOVERY_LEAN_TEST_PROJECT")
	if project == "" {
		t.Skip("set MATH_DISCOVERY_LEAN_TEST_PROJECT to a prepared Lean/Mathlib project")
	}
	prover, err := openLeanProver(project)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	statement := "((1 + 1 = 2) ∧ (2 + 2 = 4)) ∧ (3 + 3 = 6)"
	var receipts []*theoremAttempt
	for i, target := range theoremTargets(statement) {
		source, err := proofSource(target.Statement, "norm_num")
		if err != nil {
			t.Fatal(err)
		}
		proof := prover.runProof(ctx, source, "proved", "Mathlib", 60*time.Second)
		if proof.Status != "proved" {
			t.Fatalf("leaf %s: %s", target.ID, proof.Diagnostic)
		}
		receipts = append(receipts, &theoremAttempt{Target: target.ID, Recipe: "norm_num", NodeID: string(rune('a' + i)), Proof: proof})
	}
	source, err := compositionSource(statement, receipts...)
	if err != nil {
		t.Fatal(err)
	}
	proof := prover.runProof(ctx, source, "proved", "Mathlib", 60*time.Second)
	if proof.Status != "proved" {
		t.Fatalf("composition failed: %s", proof.Diagnostic)
	}
	falseSource, err := proofSource("∀ n : ℕ, n = 0", "simp")
	if err != nil {
		t.Fatal(err)
	}
	if proof := prover.runProof(ctx, falseSource, "proved", "Mathlib", 60*time.Second); proof.Status == "proved" {
		t.Fatal("false statement was accepted")
	}
}
