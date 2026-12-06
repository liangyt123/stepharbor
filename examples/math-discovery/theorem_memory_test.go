package main

import (
	"context"
	"path/filepath"
	"reflect"
	"testing"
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
