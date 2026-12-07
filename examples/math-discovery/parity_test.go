package main

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestCompositionAndReviewedDraft(t *testing.T) {
	statement := "(1 = 1) ∧ ((2 = 2) ∧ (3 = 3))"
	tree := goals(statement, "g", 0)
	if len(tree.leaves()) != 3 {
		t.Fatal("missing recursive split")
	}
	if goals("∀ x : ℕ, x = x ∧ x = x", "g", 0).Left != nil {
		t.Fatal("split across binder")
	}
	var leaves []Finding
	for _, g := range tree.leaves() {
		c := Candidate{Statement: g.Statement, Target: g.ID, Path: "rfl"}
		src, err := source(c)
		if err != nil {
			t.Fatal(err)
		}
		leaves = append(leaves, Finding{c, Receipt{Status: "proved", Source: src, SourceSHA256: digest(src)}})
	}
	c := Candidate{Statement: statement, Leaves: leaves}
	src, err := source(c)
	if err != nil || !strings.Contains(src, "And.intro") {
		t.Fatalf("composition %v", err)
	}
	leaves[1].Receipt.SourceSHA256 = "invalid"
	if _, err := source(c); err == nil {
		t.Fatal("invalid receipt accepted")
	}
	draft, err := reviewDraft("Fermat's theorem", Draft{Statement: "∀ n : ℕ, n = n", Explanation: "Translation proposal"})
	if err != nil || draft.Status != "needs-review" || draft.ProofStatus != "unverified" {
		t.Fatal(draft, err)
	}
	if _, err := reviewDraft("question", Draft{Statement: "True := by sorry", Explanation: "bad"}); err == nil {
		t.Fatal("executable draft accepted")
	}
}
func TestCompositionDAG(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	c := Config{Statement: "(1 = 1) ∧ (2 = 2)", DB: filepath.Join(t.TempDir(), "test.db"), ID: "compose-test", Rounds: 2, Budget: 3}
	ask := func(context.Context, string) (modelReply, error) { return modelReply{}, nil }
	check := func(_ context.Context, c Candidate) (Receipt, error) {
		src, err := source(c)
		status := "proved"
		if c.Target == "not" {
			status = "unproved"
		}
		return Receipt{Status: status, Source: src, SourceSHA256: digest(src)}, err
	}
	result, err := run(ctx, c, "mock", ask, check)
	if err != nil {
		t.Fatal(err)
	}
	state, err := final(result)
	if err != nil || state.Status != "proved" || state.Composition == nil {
		t.Fatalf("composition state %+v %v", state, err)
	}
	if result.Values["compose"].State == nil {
		t.Fatal("composition missing")
	}
}
func TestAuxiliaryBudgetAndMemory(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "knowledge.db")
	e := Equality{Domain: "Int", Left: "x+0", Right: "x", Path: "intro/ring"}
	c := Candidate{Statement: "∀ n : ℤ, n + 1 = 1 + n", Path: "auxiliary", Auxiliary: &e}
	lemma, err := auxiliaryCandidate(c)
	if err != nil {
		t.Fatal(err)
	}
	src, err := source(lemma)
	if err != nil {
		t.Fatal(err)
	}
	s := State{Findings: []Finding{{c, Receipt{Status: "unproved", Auxiliary: &Receipt{Status: "proved", Source: src, SourceSHA256: digest(src)}}}}}
	if used(&s) != 2 || canTryAuxiliary(&s) {
		t.Fatal("auxiliary budget")
	}
	if err := saveHints(ctx, path, "env", s); err != nil {
		t.Fatal(err)
	}
	hints, err := loadHints(ctx, path, "env", goals(c.Statement, "g", 0))
	if err != nil || len(hints) != 1 || hints[0].Auxiliary == nil {
		t.Fatalf("hints=%+v err=%v", hints, err)
	}
	hints, err = loadHints(ctx, path, "other", goals(c.Statement, "g", 0))
	if err != nil || len(hints) != 0 {
		t.Fatal("environment isolation")
	}
}
