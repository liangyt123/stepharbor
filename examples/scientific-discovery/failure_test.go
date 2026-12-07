package main

import (
	"context"
	"testing"

	"github.com/liangyt123/stepharbor/src/search"
)

func TestResearchStrategyFailurePaths(t *testing.T) {
	ctx := context.Background()
	strategy := researchStrategy()
	for _, tc := range []struct {
		name  string
		stage int
		limit int
		want  int
	}{
		{name: "empty-budget", limit: 0},
		{name: "partial-budget", limit: 2, want: 2},
		{name: "negative-candidate-filtered", stage: 1, limit: 2, want: 1},
		{name: "verification-budget", stage: 3, limit: 1, want: 1},
		{name: "exhausted-stages", stage: 4, limit: 5},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rows, err := strategy.Generate(ctx, investigation{Stage: tc.stage}, tc.limit)
			if err != nil || len(rows) != tc.want {
				t.Fatalf("generated %v, want %d: %v", rows, tc.want, err)
			}
		})
	}
	for _, tc := range []struct {
		name string
		rows []search.Evaluation[hypothesis, evidence]
	}{
		{name: "all-failed", rows: []search.Evaluation[hypothesis, evidence]{{Failed: true}, {Cancelled: true}}},
		{name: "no-evidence"},
		{name: "identity-mismatch", rows: []search.Evaluation[hypothesis, evidence]{{Candidate: hypothesis{Candidate: 1}, Value: evidence{Candidate: 2}}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			state, err := strategy.Update(ctx, investigation{}, tc.rows)
			if err == nil || strategy.Stop(state) {
				t.Fatalf("invalid evidence accepted: %+v %v", state, err)
			}
		})
	}
}

func TestResearchStrategyPartialFailureAndReproduction(t *testing.T) {
	ctx := context.Background()
	strategy := researchStrategy()
	best := evidence{Candidate: 4, Score: 3}
	state, err := strategy.Update(ctx, investigation{}, []search.Evaluation[hypothesis, evidence]{
		{Failed: true},
		{Cancelled: true},
		{Candidate: hypothesis{Candidate: 4}, Value: best},
	})
	if err != nil || state.Failed != 2 || state.Stage != 1 || state.Best.Candidate != 4 || state.Best.Score != 3 || strategy.Stop(state) {
		t.Fatalf("partial failures corrupted search: %+v %v", state, err)
	}
	for _, score := range []int{3, 4} {
		state, err := strategy.Update(ctx, investigation{Stage: 3, Best: best}, []search.Evaluation[hypothesis, evidence]{
			{Candidate: hypothesis{Candidate: 4}, Value: evidence{Candidate: 4, Score: score}},
		})
		if err != nil || state.Stage != 4 || strategy.Stop(state) != (score == 3) {
			t.Fatalf("incorrect reproduction decision: %+v %v", state, err)
		}
	}
}
