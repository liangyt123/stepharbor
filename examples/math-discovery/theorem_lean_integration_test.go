package main

import (
	"context"
	"os"
	"slices"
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

func TestMathlibPremisesRealLean(t *testing.T) {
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
	statement := "∀ n : ℕ, n + 0 = n"
	source, err := proofSource(statement, "intro")
	if err != nil {
		t.Fatal(err)
	}
	first := prover.runProof(ctx, source, "proved", "Mathlib", 60*time.Second)
	if first.Status != "error" || len(first.RemainingGoals) == 0 {
		t.Fatalf("expected unsolved goal: %+v", first)
	}
	names := prover.findPremises(ctx, source)
	if len(names) == 0 {
		t.Fatal("Mathlib find returned no parseable declarations")
	}
	// The result list is bounded, so the familiar theorem is not guaranteed
	// to occur in the first eight matches. Verify the known theorem renderer
	// independently; when present, also confirm receipt authorization.
	first.Premises = names
	if slices.Contains(names, "Nat.add_zero") && !allowsPremise(theoremAttempt{Proof: first}, "apply:Nat.add_zero") {
		t.Fatal("retrieved declaration not authorized")
	}
	source, err = proofSource(statement, "intro/apply:Nat.add_zero")
	if err != nil {
		t.Fatal(err)
	}
	proof := prover.runProof(ctx, source, "proved", "Mathlib", 60*time.Second)
	if proof.Status != "proved" {
		t.Fatalf("named theorem application failed: %s", proof.Diagnostic)
	}
}

func TestLeanSessionRealLean(t *testing.T) {
	project := os.Getenv("MATH_DISCOVERY_LEAN_TEST_PROJECT")
	if project == "" {
		t.Skip("set MATH_DISCOVERY_LEAN_TEST_PROJECT to a prepared Lean/Mathlib project")
	}
	prover, err := openLeanProver(project)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	session := startLeanDiagnosticSession(ctx, prover)
	if session == nil {
		t.Fatal("Lean server unavailable")
	}
	defer session.close()
	statement := "∀ n : ℕ, n + 0 = n"
	failed, err := proofSource(statement, "intro")
	if err != nil {
		t.Fatal(err)
	}
	p, ok := session.failedProof(ctx, failed)
	if !ok || p.Status != "error" || len(p.RemainingGoals) == 0 {
		t.Fatalf("no reusable failed-state diagnostics: %+v", p)
	}
	solved, err := proofSource(statement, "intro_simp")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := session.failedProof(ctx, solved); ok {
		t.Fatal("stale failed state contaminated new document version")
	}
	if p := prover.runProof(ctx, solved, "proved", "Mathlib", 60*time.Second); p.Status != "proved" {
		t.Fatalf("standalone recheck failed: %s", p.Diagnostic)
	}
}
