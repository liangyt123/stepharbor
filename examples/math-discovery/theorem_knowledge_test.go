package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

func TestAuxiliaryMemoryReuse(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	db := filepath.Join(t.TempDir(), "knowledge.db")
	p := fixtureAuxiliary()
	source, err := auxiliaryProofSource(p)
	if err != nil {
		t.Fatal(err)
	}
	origin := "∀ n : ℤ, n * n = n ^ 2"
	receipt := AuxiliaryReceipt{Proposal: p, NodeID: "old-lemma", Proof: FormalProof{Status: "proved", Backend: "Mathlib", Source: source, SourceSHA256: sourceDigest(source)}}
	report := TheoremReport{Statement: origin, Attempts: []theoremAttempt{{Auxiliary: &receipt}}}
	for i := 0; i < 2; i++ {
		if err := saveProofMemory(ctx, db, "env", report); err != nil {
			t.Fatal(err)
		}
	}
	goal := "∀ n : ℤ, (n + 1) ^ 2 = n * n + 2 * n + 1"
	memory, err := loadProofMemory(ctx, db, "env", goal)
	if err != nil || len(memory) != 1 || memory[0].Auxiliary == nil || memory[0].Auxiliary.Origin != origin {
		t.Fatalf("memory=%+v err=%v", memory, err)
	}
	for _, wrong := range []struct{ env, goal string }{{"other", goal}, {"env", "∀ n : ℕ, n + 0 = n"}, {"env", origin}} {
		hints, err := loadProofMemory(ctx, db, wrong.env, wrong.goal)
		if err != nil || len(hints) != 0 {
			t.Fatalf("unexpected memory=%+v err=%v", hints, err)
		}
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]string{"response": "{\"Recipes\":[\"intro\"]}"})
	}))
	defer server.Close()
	t.Setenv("MATH_DISCOVERY_OLLAMA_URL", server.URL)
	// Historical success deliberately fails the current recheck. It must
	// not be used or become a successful proof in the new run.
	check := func(_ context.Context, source, recipe string) FormalProof {
		proof := FormalProof{Status: "error", Backend: "test-only", Source: source, SourceSHA256: sourceDigest(source)}
		if recipe == "intro" {
			proof.RemainingGoals = []string{"goal"}
		}
		return proof
	}
	run := func(resume bool, hints []ProofMemoryEntry) (TheoremReport, error) {
		return executeTheoremWithMemory(ctx, db, "new-goal", "fixture", goal, 2, 3, false, resume, "env", check, true, hints)
	}
	r, err := run(false, memory)
	if err != nil || r.ProofStatus != "unproved" || len(r.Attempts) != 2 {
		t.Fatalf("result=%+v err=%v", r, err)
	}
	attempt := r.Attempts[1]
	if attempt.Auxiliary == nil || attempt.Auxiliary.MemoryID != memory[0].Auxiliary.ID || attempt.Auxiliary.NodeID == receipt.NodeID || attempt.Proof.Backend != "not-run" {
		t.Fatalf("historical receipt was not rechecked: %+v", attempt)
	}
	restored, err := run(true, nil)
	if err != nil || !reflect.DeepEqual(r, restored) {
		t.Fatalf("memory reuse resume mismatch: %v", err)
	}
}

func TestAuxiliaryMemoryRejectsInvalidReceipt(t *testing.T) {
	ctx := context.Background()
	db := filepath.Join(t.TempDir(), "knowledge.db")
	p := fixtureAuxiliary()
	source, err := auxiliaryProofSource(p)
	if err != nil {
		t.Fatal(err)
	}
	receipt := AuxiliaryReceipt{Proposal: p, NodeID: "lemma", Proof: FormalProof{Status: "proved", Backend: "Mathlib", Source: source, SourceSHA256: "wrong"}}
	if err := saveProofMemory(ctx, db, "env", TheoremReport{Statement: "True", Attempts: []theoremAttempt{{Auxiliary: &receipt}}}); err == nil {
		t.Fatal("altered receipt persisted")
	}
}
