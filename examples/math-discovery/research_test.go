package main

import (
	"context"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

func TestOfflineResume(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	for _, c := range []Config{{Statement: "∀ x : ℤ, x + 0 = x"}, {Topic: "public arithmetic identities"}} {
		c.DB = filepath.Join(t.TempDir(), "temp.db")
		c.ID = "test"
		c.Offline = true
		c.Rounds = 2
		c.Budget = 4
		first, err := run(ctx, c, "offline", nil, verify(nil, true))
		if err != nil {
			t.Fatal(err)
		}
		state, err := final(first)
		if err != nil || state.Status == "proved" || len(state.Findings) != 4 {
			t.Fatalf("state=%+v err=%v", state, err)
		}
		if c.Topic != "" && state.Findings[1].Receipt.Status != "refuted" {
			t.Fatalf("missing exact witness: %+v", state)
		}
		c.Resume = true
		next, err := run(ctx, c, "offline", nil, verify(nil, true))
		if err != nil || !reflect.DeepEqual(first, next) {
			t.Fatalf("resume mismatch: %v", err)
		}
	}
}
func TestProofBoundary(t *testing.T) {
	if _, err := source(Candidate{Statement: "True", Path: "sorry"}); err == nil {
		t.Fatal("unsafe tactic accepted")
	}
	if allowedAxioms("'research_goal' depends on axioms: [sorryAx]") || allowedAxioms("") || !allowedAxioms("'research_goal' depends on axioms: [propext, Classical.choice, Quot.sound]") {
		t.Fatal("axiom policy")
	}
}
