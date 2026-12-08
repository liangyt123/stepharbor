package optimizer

import (
	"context"
	"testing"

	recordcodec "github.com/liangyt123/stepharbor/plugins/codec/record"
	"github.com/liangyt123/stepharbor/src/workflow"
)

func TestLinear(t *testing.T) {
	step := func(next ...string) workflow.Step[int] {
		return workflow.Step[int]{ReplaySafe: true, Next: next, Run: func(_ context.Context, _ workflow.StepContext, n int) (workflow.Outcome[int], error) {
			return workflow.Continue(n), nil
		}}
	}
	p, err := workflow.Build(workflow.Spec[int, int]{Codec: recordcodec.RecordOptions{}, Name: "linear", Version: "1", Start: "a",
		Result: func(n int) int { return n }, InlinePolicy: Linear(3),
		Steps: map[string]workflow.Step[int]{
			"a": step("b", "c"), "b": step("d"), "c": step("d"), "d": step("e"), "e": step(),
		}})
	if err != nil {
		t.Fatal(err)
	}
	plan := p.ExecutionPlan()
	if plan.MaxInlineSteps != 3 {
		t.Fatalf("limit=%d", plan.MaxInlineSteps)
	}
	for _, edge := range plan.Edges {
		if edge.InlineEligible != (edge.From == "d" && edge.To == "e") {
			t.Fatalf("unexpected permission: %+v", edge)
		}
	}
}
