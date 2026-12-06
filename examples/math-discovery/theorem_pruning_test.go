package main

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestArithmeticCounterexample(t *testing.T) {
	p := fixtureAuxiliary()
	if w := findArithmeticCounterexample(p); w != nil {
		t.Fatalf("true identity rejected: %+v", w)
	}
	p.Left, p.Right = "x-x", "x"
	if w := findArithmeticCounterexample(p); w == nil || w.X != 1 || w.Left != "0" || w.Right != "1" {
		t.Fatalf("missing counterexample: %+v", w)
	}
	p.Domain, p.Left, p.Right = "Nat", "x-y", "x"
	if w := findArithmeticCounterexample(p); w == nil || w.X != 1 || w.Y != 1 {
		t.Fatalf("Nat subtraction mismatch: %+v", w)
	}
	p.Left, p.Right = "x-y", "0"
	if w := findArithmeticCounterexample(p); w == nil || w.X != 1 || w.Y != 0 {
		t.Fatalf("Nat subtraction mismatch: %+v", w)
	}
}

func TestDiscoveryCounterexampleSkipsLean(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	p := fixtureAuxiliary()
	p.Left, p.Right = "x+1", "x"
	calls := 0
	r, err := executeDiscoveryWith(ctx, filepath.Join(t.TempDir(), "prune.db"), "prune", "fixture", "integer identities", 1, false, false, "mock",
		func(context.Context, []DiscoveryFinding, int) (*AuxiliaryProposal, error) { return &p, nil },
		func(context.Context, string, string) FormalProof {
			calls++
			return FormalProof{}
		})
	if err != nil || calls != 0 || len(r.Findings) != 1 || r.Findings[0].Status != "refuted" || r.Pruning.Counterexamples != 1 {
		t.Fatalf("report=%+v calls=%d err=%v", r, calls, err)
	}
}

func TestDisplayRankingIsHeuristic(t *testing.T) {
	first := leanStateDisplayHash("Proof.lean:5:2: error: unsolved goals\nx : Nat\n⊢ x = x\n")
	second := leanStateDisplayHash("Proof.lean:9:2: error: unsolved goals\nx : Nat\n⊢ x = x\n")
	other := leanStateDisplayHash("Proof.lean:9:2: error: unsolved goals\nx : Int\n⊢ x = x\n")
	if first == "" || first != second || first == other {
		t.Fatal("display hash failed to preserve context")
	}
	attempt := func(id, recipe, parent, hash string) theoremAttempt {
		return theoremAttempt{NodeID: id, Recipe: recipe, ContinuationOf: parent, Proof: FormalProof{Status: "error", RemainingGoals: []string{"x = x"}, StateDisplayHash: hash}}
	}
	history := []theoremAttempt{
		attempt("a", "intro", "", first),
		attempt("b", "intro/simp", "a", first),
		attempt("c", "constructor", "", other),
		attempt("d", "intro/omega", "a", first),
	}
	var stats ProofPruningStats
	ranked := rankedContinuationParents(history, &stats)
	if len(ranked) != 4 || ranked[0].NodeID != "c" || ranked[1].NodeID != "a" || stats.StagnantDisplays != 2 || stats.RepeatedDisplays != 2 || stats.DeferredParents != 0 {
		t.Fatalf("rank=%+v stats=%+v", ranked, stats)
	}
	// An ambiguous display never invalidates an otherwise valid path.
	if !canContinue(history[1]) {
		t.Fatal("heuristic state collision hard-pruned path")
	}
}

func TestExhaustedParentDoesNotOccupyBeam(t *testing.T) {
	prefix := theoremAttempt{NodeID: "first", Recipe: "intro", Proof: FormalProof{Status: "error", RemainingGoals: []string{"True"}}}
	history := []theoremAttempt{prefix}
	for _, action := range continuationActions {
		history = append(history, theoremAttempt{Recipe: "intro/" + action, ContinuationOf: prefix.NodeID, Proof: FormalProof{Status: "error"}})
	}
	history = append(history, theoremAttempt{NodeID: "second", Recipe: "constructor", Proof: FormalProof{Status: "error", RemainingGoals: []string{"True"}}})
	var stats ProofPruningStats
	ranked := rankedContinuationParents(history, &stats)
	if len(ranked) != 1 || ranked[0].NodeID != "second" || stats.ExhaustedParents != 1 {
		t.Fatalf("rank=%+v stats=%+v", ranked, stats)
	}
}

func TestAncestorCycleAndInterleavedFrontier(t *testing.T) {
	makeAttempt := func(id, path, parent, hash string) theoremAttempt {
		return theoremAttempt{NodeID: id, Recipe: path, ContinuationOf: parent, Proof: FormalProof{Status: "error", StateDisplayHash: hash, RemainingGoals: []string{"True"}}}
	}
	history := []theoremAttempt{
		makeAttempt("a", "intro", "", "state-a"),
		makeAttempt("b", "intro/simp", "a", "state-b"),
		makeAttempt("c", "intro/simp/constructor", "b", "state-a"),
		makeAttempt("d", "constructor", "", "state-d"),
		makeAttempt("e", "simp", "", "state-e"),
		makeAttempt("f", "ring", "", "state-f"),
	}
	available, stats := rankedAvailableRecipes(history, false)
	if stats.CycleDisplays != 1 || stats.BeamWidthPeak != 5 || stats.DeferredParents != 1 || stats.SelectedParents != 5 {
		t.Fatalf("unexpected frontier: %+v", stats)
	}
	prefixes := map[string]bool{}
	for _, recipe := range available[:min(5, len(available))] {
		index := strings.LastIndex(recipe, "/")
		if index < 0 {
			t.Fatalf("expected continuation: %q", recipe)
		}
		prefixes[recipe[:index]] = true
	}
	if len(prefixes) != 5 {
		t.Fatalf("frontier not interleaved: %v", available[:5])
	}
}
