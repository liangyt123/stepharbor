package main

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/liangyt123/stepharbor/src/orchestration"
	"github.com/liangyt123/stepharbor/src/queue"
	"github.com/liangyt123/stepharbor/src/workflow"
)

type failedResearchJoin struct {
	rows []orchestration.ChildResult
	err  error
}

func (j failedResearchJoin) Results(context.Context, orchestration.Group) ([]orchestration.ChildResult, error) {
	return j.rows, j.err
}

func (failedResearchJoin) SpawnTransition(orchestration.Group, []queue.Job) orchestration.SpawnPlan {
	return orchestration.SpawnPlan{Effect: func(queue.Transaction) error {
		return errors.New("unexpected spawn")
	}}
}

func TestResearchRejectsIncompleteEvidence(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		name  string
		state question
		info  workflow.StepContext
		rows  []orchestration.ChildResult
		want  string
	}{
		{name: "negative-depth", state: question{Depth: -1}, want: "invalid depth"},
		{name: "depth-limit", state: question{Depth: 3}, want: "invalid depth"},
		{name: "long-path", state: question{Path: strings.Repeat("q", 33)}, want: "invalid depth"},
		{name: "timeout", state: question{Depth: 1}, info: workflow.StepContext{TimedOut: true}, want: "subtree timed out"},
		{name: "missing-child", state: question{Depth: 1}, info: workflow.StepContext{HasEvent: true}, want: "missing subquestion"},
		{name: "failed-child", state: question{Depth: 1}, info: workflow.StepContext{HasEvent: true}, rows: []orchestration.ChildResult{{Failed: true}, {}}, want: "subquestion failed"},
		{name: "cancelled-child", state: question{Depth: 1}, info: workflow.StepContext{HasEvent: true}, rows: []orchestration.ChildResult{{Cancelled: true}, {}}, want: "subquestion failed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root, _, err := plans(failedResearchJoin{rows: tc.rows})
			if err != nil {
				t.Fatal(err)
			}
			out, err := root.Execute(ctx, "investigate", tc.info, tc.state)
			if err == nil || !strings.Contains(err.Error(), tc.want) || out.Complete {
				t.Fatalf("invalid evidence accepted: %+v err=%v", out, err)
			}
		})
	}
}
