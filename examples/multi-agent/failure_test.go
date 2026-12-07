package main

import (
	"context"
	"testing"

	"github.com/liangyt123/stepharbor/src/search"
	"github.com/liangyt123/stepharbor/src/workflow"
)

func TestReviewFailurePaths(t *testing.T) {
	ctx := context.Background()
	strategy, child, err := reviewSetup()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := strategy.Generate(ctx, discussion{}, 1); err == nil {
		t.Fatal("accepted insufficient quorum budget")
	}
	if _, err := child.Execute(ctx, "review", workflow.StepContext{}, proposal{Role: "unknown"}); err == nil {
		t.Fatal("accepted unknown reviewer")
	}
	good := search.Evaluation[proposal, verdict]{Candidate: proposal{Role: "correctness"}, Value: verdict{Role: "correctness", Approved: true}}
	risk := search.Evaluation[proposal, verdict]{Candidate: proposal{Role: "risk"}, Value: verdict{Role: "risk", Approved: true}}
	for _, tc := range []struct {
		name string
		rows []search.Evaluation[proposal, verdict]
	}{
		{name: "missing", rows: []search.Evaluation[proposal, verdict]{good}},
		{name: "failed", rows: []search.Evaluation[proposal, verdict]{good, {Candidate: risk.Candidate, Failed: true}}},
		{name: "cancelled", rows: []search.Evaluation[proposal, verdict]{good, {Candidate: risk.Candidate, Cancelled: true}}},
		{name: "wrong-role", rows: []search.Evaluation[proposal, verdict]{good, {Candidate: risk.Candidate, Value: good.Value}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			state, err := strategy.Update(ctx, discussion{Draft: "proposal"}, tc.rows)
			if err == nil || strategy.Stop(state) {
				t.Fatalf("invalid review accepted: %+v err=%v", state, err)
			}
		})
	}
	risk.Value.Approved, risk.Value.Feedback = false, "rollback"
	state, err := strategy.Update(ctx, discussion{Draft: "proposal"}, []search.Evaluation[proposal, verdict]{good, risk})
	if err != nil || strategy.Stop(state) || state.Round != 1 || state.Draft != "proposal; rollback" {
		t.Fatalf("rejected review must trigger revision: %+v err=%v", state, err)
	}
}
