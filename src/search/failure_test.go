package search_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	recordcodec "github.com/liangyt123/stepharbor/plugins/codec/record"
	"github.com/liangyt123/stepharbor/src/orchestration"
	"github.com/liangyt123/stepharbor/src/queue"
	"github.com/liangyt123/stepharbor/src/search"
	"github.com/liangyt123/stepharbor/src/workflow"
)

type failureJoin struct {
	rows  []orchestration.ChildResult
	err   error
	reads int
}

func (j *failureJoin) Results(context.Context, orchestration.Group) ([]orchestration.ChildResult, error) {
	j.reads++
	return j.rows, j.err
}

func (j *failureJoin) SpawnTransition(orchestration.Group, []queue.Job) orchestration.SpawnPlan {
	return orchestration.SpawnPlan{Effect: func(queue.Transaction) error {
		return errors.New("unexpected spawn")
	}}
}

func TestSearchRejectsInvalidCheckpointsAndReceipts(t *testing.T) {
	ctx := context.Background()
	child, err := workflow.Build(workflow.Spec[int, int]{Codec: recordcodec.RecordOptions{}, Name: "evaluate", Version: "1", Start: "run", Result: func(n int) int { return n },
		Steps: map[string]workflow.Step[int]{"run": {Run: func(_ context.Context, _ workflow.StepContext, n int) (workflow.Outcome[int], error) {
			return workflow.Complete(n), nil
		}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	group := orchestration.NewGroup("parent", 1, 0, time.Now().Add(time.Minute))
	cause := errors.New("join storage unavailable")
	for _, tc := range []struct {
		name   string
		mutate func(*search.State[int, int], *workflow.StepContext)
		rows   []orchestration.ChildResult
		err    error
		want   string
		reads  int
	}{
		{name: "negative round", mutate: func(s *search.State[int, int], _ *workflow.StepContext) { s.Round = -1 }, want: "invalid checkpoint"},
		{name: "negative issued", mutate: func(s *search.State[int, int], _ *workflow.StepContext) { s.Issued = -1 }, want: "invalid checkpoint"},
		{name: "terminal checkpoint", mutate: func(s *search.State[int, int], _ *workflow.StepContext) { s.Status = search.Converged }, want: "invalid checkpoint"},
		{name: "wrong parent", mutate: func(_ *search.State[int, int], i *workflow.StepContext) { i.JobID = "other" }, want: "wait/checkpoint mismatch"},
		{name: "wrong wait key", mutate: func(_ *search.State[int, int], i *workflow.StepContext) { i.WaitKey = "other" }, want: "wait/checkpoint mismatch"},
		{name: "empty pending", mutate: func(s *search.State[int, int], _ *workflow.StepContext) { s.Pending = nil }, want: "wait/checkpoint mismatch"},
		{name: "missing event", mutate: func(_ *search.State[int, int], i *workflow.StepContext) { i.HasEvent = false }, want: "missing join event"},
		{name: "pending without wait", mutate: func(_ *search.State[int, int], i *workflow.StepContext) { i.WaitKey = "" }, want: "pending candidates without wait"},
		{name: "backend failure", err: cause, want: cause.Error(), reads: 1},
		{name: "incomplete join", want: "incomplete join", reads: 1},
		{name: "incorrect index", rows: []orchestration.ChildResult{{ID: group.ChildID(0), Index: 1}}, want: "receipt order mismatch", reads: 1},
		{name: "incorrect child identity", rows: []orchestration.ChildResult{{ID: "unrelated"}}, want: "receipt order mismatch", reads: 1},
		{name: "corrupt result", rows: []orchestration.ChildResult{{ID: group.ChildID(0), Payload: []byte("invalid record")}}, want: "decode evaluation", reads: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			join := &failureJoin{rows: tc.rows, err: tc.err}
			strategy := search.Strategy[int, int, int]{
				Generate: func(context.Context, int, int) ([]int, error) {
					t.Fatal("unexpected generation")
					return nil, nil
				},
				Update: func(context.Context, int, []search.Evaluation[int, int]) (int, error) {
					t.Fatal("invalid receipt reached business update")
					return 0, nil
				},
				Stop: func(int) bool { return false },
			}
			p, err := search.Build("parent", "1", search.Limits{MaxRounds: 2, MaxPerRound: 2, MaxCandidates: 4, RoundTimeout: time.Minute}, strategy, child, join)
			if err != nil {
				t.Fatal(err)
			}
			state := search.State[int, int]{Data: 7, Issued: 1, Pending: []int{9}, Group: group}
			info := workflow.StepContext{JobID: "parent", WaitKey: group.Key(), HasEvent: true}
			if tc.mutate != nil {
				tc.mutate(&state, &info)
			}
			out, err := p.Execute(ctx, "round", info, state)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error=%v, want %q", err, tc.want)
			}
			if tc.err != nil && !errors.Is(err, tc.err) {
				t.Fatalf("lost original backend error: %v", err)
			}
			if out.Complete || out.Next != "" || out.Wait != nil || out.Effect != nil || out.Spawn != nil {
				t.Fatalf("invalid input produced a transition: %+v", out)
			}
			if join.reads != tc.reads {
				t.Fatalf("join reads=%d, want %d", join.reads, tc.reads)
			}
		})
	}
}
