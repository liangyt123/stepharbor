package main

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

func TestAdaptiveSelectionPrunesSeenAndHonorsBudget(t *testing.T) {
	old := Candidate{[]int64{1}, []int64{1}}
	fresh := Candidate{[]int64{2}, []int64{2}}
	s := State{
		Round: 1, ResearchParent: "r01-b01",
		Seen:       map[string]bool{candidateKey(old): true},
		Candidates: []Candidate{old, fresh, fresh, {[]int64{3}, []int64{4}}},
	}
	out := selectBranches(s, 1)
	if len(out) != 1 || out[0].Node.Index != 1 || out[0].Node.Parent != "r01-b01" {
		t.Fatalf("unexpected branches: %+v", out)
	}
	out = selectBranches(s, 8)
	if len(out) != 2 || out[1].Node.Index != 3 {
		t.Fatalf("unexpected deduplicated branches: %+v", out)
	}
}

func TestAdaptiveOfflineBudgetAndResume(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	db := filepath.Join(t.TempDir(), "adaptive.db")
	s, err := executeResearchDAG(ctx, db, "adaptive-test", false, 3, 3, "fixture", "", true, true, nil, goalPolicy{})
	if err != nil {
		t.Fatal(err)
	}
	if s.Round != 2 || s.Issued != 3 || s.SearchStatus != "candidate_limit" || len(s.ResearchNodes) != 3 {
		t.Fatalf("unexpected search: %+v", s)
	}
	if s.ResearchNodes[0].Parent != "" || s.ResearchNodes[1].Parent != "" || s.ResearchNodes[2].Parent != s.ResearchNodes[0].ID {
		t.Fatalf("unexpected lineage: %+v", s.ResearchNodes)
	}
	if len(s.DecisionHistory) != 2 || len(s.DecisionSources) != 2 {
		t.Fatalf("missing decisions: %+v", s)
	}
	restored, err := executeResearchDAG(ctx, db, "adaptive-test", true, 3, 3, "fixture", "", true, true, nil, goalPolicy{})
	if err != nil || restored.Issued != s.Issued || restored.SearchStatus != s.SearchStatus || len(restored.ResearchNodes) != len(s.ResearchNodes) {
		t.Fatalf("resume=%+v err=%v", restored, err)
	}
}
