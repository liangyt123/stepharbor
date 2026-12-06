package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestProofPathSource(t *testing.T) {
	source, err := proofSource("∀ x : ℤ, x + 0 = x", "intro/simp")
	if err != nil || !strings.Contains(source, "  intro\n  simp\n") {
		t.Fatalf("source=%s err=%v", source, err)
	}
	for _, path := range []string{"intro/run_tac", "intro/simp; sorry", "intro//simp", "intro/intro/intro/intro/simp", "intro/intro_omega"} {
		if _, err := proofSource("True", path); err == nil {
			t.Fatalf("invalid proof path accepted: %q", path)
		}
	}
}

func TestProofContinuationGraph(t *testing.T) {
	// A fixture checks durable scheduling and replay, not Lean validity.
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct{ Prompt string }
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		path := "intro"
		if strings.Contains(req.Prompt, "intro/simp") {
			path = "intro/simp"
		}
		payload, _ := json.Marshal(map[string]any{"Recipes": []string{path}})
		_ = json.NewEncoder(w).Encode(map[string]any{"response": string(payload)})
	}))
	defer server.Close()
	t.Setenv("MATH_DISCOVERY_OLLAMA_URL", server.URL)
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	db := filepath.Join(t.TempDir(), "continuation.db")
	check := func(_ context.Context, source, recipe string) FormalProof {
		p := FormalProof{Source: source, SourceSHA256: sourceDigest(source), Backend: "test-only", Status: "error"}
		if recipe == "intro" {
			p.RemainingGoals = []string{"x + 0 = x"}
			p.Diagnostic = "unsolved goals"
		}
		if recipe == "intro/simp" {
			p.Status = "proved"
		}
		return p
	}
	run := func(resume bool) (TheoremReport, error) {
		return executeTheoremWithChecker(ctx, db, "continue", "fixture", "∀ x : ℤ, x + 0 = x", 2, 4, false, resume, "mock-path-checker", check)
	}
	r, err := run(false)
	if err != nil {
		t.Fatal(err)
	}
	if r.ProofStatus != "proved" || len(r.Attempts) != 2 || r.Attempts[1].Recipe != "intro/simp" || r.Attempts[1].ContinuationOf != r.Attempts[0].NodeID {
		t.Fatalf("unexpected proof path: %+v", r)
	}
	for _, n := range r.GraphNodes {
		if n.ID == r.Attempts[1].NodeID && !reflect.DeepEqual(n.DependsOn, []string{"r02-plan", r.Attempts[0].NodeID}) {
			t.Fatalf("unexpected predecessor: %+v", n)
		}
	}
	restored, err := run(true)
	if err != nil || !reflect.DeepEqual(r, restored) {
		t.Fatalf("continuation resume mismatch: %v", err)
	}
}

func TestContinuationRequiresUnsolvedGoal(t *testing.T) {
	a := theoremAttempt{Recipe: "intro", NodeID: "old", Proof: FormalProof{Status: "error"}}
	if got := continuationParent("intro/simp", []theoremAttempt{a}); got != "" {
		t.Fatalf("unexpected continuation: %s", got)
	}
	a.Proof.RemainingGoals = []string{"True"}
	if got := continuationParent("intro/simp", []theoremAttempt{a}); got != "old" {
		t.Fatalf("missing continuation: %s", got)
	}
	a.Proof.Status = "proved"
	if got := continuationParent("intro/simp", []theoremAttempt{a}); got != "" {
		t.Fatalf("proved goal extended: %s", got)
	}
}
