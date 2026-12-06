package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

func TestProofMemoryPersistence(t *testing.T) {
	ctx := context.Background()
	db := filepath.Join(t.TempDir(), "memory.db")
	goal := "∀ n : ℕ, n + 0 = n"
	receipt := func(recipe, status, backend string) theoremAttempt {
		source, err := proofSource(goal, recipe)
		if err != nil {
			t.Fatal(err)
		}
		return theoremAttempt{Recipe: recipe, Proof: FormalProof{Status: status, Backend: backend, Source: source, SourceSHA256: sourceDigest(source)}}
	}
	report := TheoremReport{Statement: goal, Attempts: []theoremAttempt{
		receipt("intro_simp", "proved", "Mathlib"),
		receipt("ring", "error", "Mathlib"),
		receipt("omega", "proved", "test-only"),
	}}
	for i := 0; i < 2; i++ {
		if err := saveProofMemory(ctx, db, "env1", report); err != nil {
			t.Fatal(err)
		}
	}
	memory, err := loadProofMemory(ctx, db, "env1", goal)
	if err != nil || len(memory) != 2 || !memory[0].Proved || memory[0].Recipe != "intro_simp" {
		t.Fatalf("memory=%+v err=%v", memory, err)
	}
	got := prioritizeRemembered([]string{"ring", "omega", "intro_simp"}, memory)
	if !reflect.DeepEqual(got, []string{"intro_simp", "omega", "ring"}) {
		t.Fatalf("rank=%v", got)
	}
	other, err := loadProofMemory(ctx, db, "env2", goal)
	if err != nil || len(other) != 0 {
		t.Fatalf("environment leak: %v %v", other, err)
	}
	other, err = loadProofMemory(ctx, db, "env1", "∀ n : ℕ, n + 1 = n")
	if err != nil || len(other) != 0 {
		t.Fatalf("unexpected nonidentical goal match: %v %v", other, err)
	}
}

func TestProofMemoryDAGSnapshot(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer server.Close()
	t.Setenv("MATH_DISCOVERY_OLLAMA_URL", server.URL)
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	db := filepath.Join(t.TempDir(), "memory-dag.db")
	goal := "∀ n : ℕ, n + 0 = n"
	history := []ProofMemoryEntry{{Statement: goal, Recipe: "intro_simp", Proved: true}}
	// Test-only checker deliberately fails the remembered proof. The
	// historical success must not become a current proof result.
	check := func(_ context.Context, source, _ string) FormalProof {
		return FormalProof{Status: "error", Backend: "test-only", Source: source, SourceSHA256: sourceDigest(source)}
	}
	run := func(resume bool, hints []ProofMemoryEntry) (TheoremReport, error) {
		return executeTheoremWithMemory(ctx, db, "remember", "fixture", goal, 1, 1, false, resume, "mock-memory", check, false, hints)
	}
	first, err := run(false, history)
	if err != nil {
		t.Fatal(err)
	}
	if first.ProofStatus != "unproved" || len(first.Attempts) != 1 || first.Attempts[0].Recipe != "intro_simp" || !reflect.DeepEqual(first.Memory, history) {
		t.Fatalf("unexpected remembered attempt: %+v", first)
	}
	restored, err := run(true, []ProofMemoryEntry{{Statement: goal, Recipe: "omega", Proved: true}})
	if err != nil || !reflect.DeepEqual(first, restored) {
		t.Fatalf("memory snapshot changed on resume: %v", err)
	}
}
