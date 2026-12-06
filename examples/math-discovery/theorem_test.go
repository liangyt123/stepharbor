package main

import (
	"context"
	"net/http"
	"net/http/httptest"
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

func TestConjunctionDecompositionAndReplay(t *testing.T) {
	statement := "(∀ x : ℤ, x + 0 = x) ∧ (2 + 2 = 4)"
	parts := splitConjunction(statement)
	if len(parts) != 2 {
		t.Fatalf("parts=%v", parts)
	}
	for _, s := range []string{"∀ x : ℤ, x = x ∧ x = x", "True → True ∧ True", "True ∧ True ∨ False"} {
		if splitConjunction(s) != nil {
			t.Fatalf("ambiguous split: %s", s)
		}
	}
	receipt := func(target, node, recipe, goal string) *theoremAttempt {
		source, err := proofSource(goal, recipe)
		if err != nil {
			t.Fatal(err)
		}
		return &theoremAttempt{Target: target, NodeID: node, Recipe: recipe, Proof: FormalProof{Status: "proved", Source: source, SourceSHA256: sourceDigest(source)}}
	}
	left := receipt("left", "r01-proof-1", "intro_simp", parts[0])
	right := receipt("right", "r01-proof-2", "norm_num", parts[1])
	source, err := compositionSource(statement, left, right)
	if err != nil || !strings.Contains(source, "theorem research_goal : ("+statement+")") || !strings.Contains(source, "And.intro research_left research_right") {
		t.Fatalf("source=%s err=%v", source, err)
	}
	right.Proof.Status = "error"
	if _, err := compositionSource(statement, left, right); err == nil {
		t.Fatal("failed lemma accepted")
	}
	right.Proof.Status = "proved"
	right.Proof.Source += " "
	if _, err := compositionSource(statement, left, right); err == nil {
		t.Fatal("altered receipt accepted")
	}
}

func TestConjunctionDAGOffline(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	db := filepath.Join(t.TempDir(), "conjunction.db")
	r, err := executeTheorem(ctx, db, "pair", "fixture", "(True) ∧ (True)", 2, 4, true, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	if r.ProofStatus != "unproved" || len(r.Lemmas) != 2 || len(r.Attempts) != 4 || r.Composition != nil {
		t.Fatalf("unexpected result: %+v", r)
	}
	targets := map[string]bool{}
	for _, a := range r.Attempts {
		targets[a.Target] = true
	}
	if !targets["left"] || !targets["right"] {
		t.Fatalf("missing target: %+v", r.Attempts)
	}
}

func TestConjunctionCompositionDAG(t *testing.T) {
	// Deliberately fake both inference and proof checking. This validates
	// the graph/receipt flow, not mathematical correctness.
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer server.Close()
	t.Setenv("MATH_DISCOVERY_OLLAMA_URL", server.URL)
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	db := filepath.Join(t.TempDir(), "compose.db")
	statement := "(True) ∧ (True)"
	check := func(_ context.Context, source, recipe string) FormalProof {
		status := "error"
		if recipe == "ring" || recipe == "compose" {
			status = "proved"
		}
		return FormalProof{Status: status, Source: source, SourceSHA256: sourceDigest(source), Backend: "test-only"}
	}
	r, err := executeTheoremWithChecker(ctx, db, "compose", "fixture", statement, 2, 4, false, false, "mock-checker", check)
	if err != nil {
		t.Fatal(err)
	}
	if r.ProofStatus != "proved" || r.Composition == nil || r.Composition.Backend != "test-only" || len(r.GraphNodes) != 6 {
		t.Fatalf("unexpected graph: %+v", r)
	}
	node := r.GraphNodes[len(r.GraphNodes)-1]
	if node.ID != "compose" || !reflect.DeepEqual(node.DependsOn, []string{"r01-join", "r01-proof-1", "r01-proof-3"}) {
		t.Fatalf("unexpected dependencies: %+v", node)
	}
	restored, err := executeTheoremWithChecker(ctx, db, "compose", "fixture", statement, 2, 4, false, true, "mock-checker", check)
	if err != nil || !reflect.DeepEqual(r, restored) {
		t.Fatalf("composition resume mismatch: %v", err)
	}
}

func TestRecursiveConjunctionDAG(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer server.Close()
	t.Setenv("MATH_DISCOVERY_OLLAMA_URL", server.URL)
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	statement := "((True) ∧ (True)) ∧ ((True) ∧ (True))"
	db := filepath.Join(t.TempDir(), "recursive.db")
	check := func(_ context.Context, source, recipe string) FormalProof {
		status := "error"
		if recipe == "ring" || recipe == "compose" {
			status = "proved"
		}
		return FormalProof{Status: status, Source: source, SourceSHA256: sourceDigest(source), Backend: "test-only"}
	}
	r, err := executeTheoremWithChecker(ctx, db, "recursive", "fixture", statement, 3, 6, false, false, "mock-checker", check)
	if err != nil {
		t.Fatal(err)
	}
	if r.ProofStatus != "proved" || len(r.Targets) != 4 || len(r.Attempts) != 6 || r.Composition == nil {
		t.Fatalf("unexpected recursive result: %+v", r)
	}
	node := r.GraphNodes[len(r.GraphNodes)-1]
	if node.ID != "compose" || len(node.DependsOn) != 5 || !strings.Contains(r.Composition.Source, "And.intro (And.intro research_left_left research_left_right) (And.intro research_right_left research_right_right)") {
		t.Fatalf("invalid recursive composition: %+v", r)
	}
	restored, err := executeTheoremWithChecker(ctx, db, "recursive", "fixture", statement, 3, 6, false, true, "mock-checker", check)
	if err != nil || !reflect.DeepEqual(r, restored) {
		t.Fatalf("recursive resume mismatch: %v", err)
	}
}

func TestRemainingLeanGoals(t *testing.T) {
	output := "Proof.lean:5:2: error: unsolved goals\ncase left\nn : ℕ\n⊢ n + 0 = n\ncase right\n⊢ True\n"
	if goals := remainingLeanGoals(output); !reflect.DeepEqual(goals, []string{"n + 0 = n", "True"}) {
		t.Fatalf("goals=%v", goals)
	}
}
