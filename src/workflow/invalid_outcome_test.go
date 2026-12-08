package workflow_test

import (
	"context"
	"strings"
	"testing"
	"time"

	recordcodec "github.com/liangyt123/stepharbor/plugins/codec/record"
	"github.com/liangyt123/stepharbor/src/queue"
	"github.com/liangyt123/stepharbor/src/workflow"
)

// Invalid domain outcomes must never become a queue transition, even when
// every possible next step is declared and the graph itself is valid.
func TestInvalidBusinessOutcomes(t *testing.T) {
	for _, tc := range []struct {
		name string
		out  workflow.Outcome[int]
		want string
	}{
		{name: "ambiguous-branch", out: workflow.Continue(1), want: "must select a next step"},
		{name: "unknown-next", out: workflow.GoTo(1, "missing"), want: "undeclared transition"},
		{name: "complete-and-next", out: workflow.Outcome[int]{Complete: true, Next: "left"}, want: "conflicting transitions"},
		{name: "wait-and-next", out: workflow.Outcome[int]{Next: "right", Wait: &queue.Wait{Key: "ready", Deadline: time.Now().Add(time.Minute)}}, want: "conflicting transitions"},
		{name: "empty-wait-key", out: workflow.Wait(1, "", time.Now().Add(time.Minute)), want: "wait requires key and deadline"},
		{name: "missing-wait-deadline", out: workflow.Wait(1, "ready", time.Time{}), want: "wait requires key and deadline"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			terminal := workflow.Step[int]{Run: func(_ context.Context, _ workflow.StepContext, state int) (workflow.Outcome[int], error) {
				return workflow.Complete(state), nil
			}}
			p, err := workflow.Build(workflow.Spec[int, int]{Codec: recordcodec.RecordOptions{}, Name: "invalid-business", Version: "1", Start: "branch",
				Result: func(n int) int { return n },
				Steps: map[string]workflow.Step[int]{
					"branch": {Next: []string{"left", "right"}, Run: func(context.Context, workflow.StepContext, int) (workflow.Outcome[int], error) {
						return tc.out, nil
					}},
					"left": terminal, "right": terminal,
				},
			})
			if err != nil {
				t.Fatal(err)
			}
			_, err = p.Execute(context.Background(), "branch", workflow.StepContext{JobID: "root"}, 0)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("expected %q, got %v", tc.want, err)
			}
		})
	}
}
