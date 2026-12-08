package workflow

import (
	"context"
	"errors"
	"testing"

	recordcodec "github.com/liangyt123/stepharbor/plugins/codec/record"
	"github.com/liangyt123/stepharbor/src/queue"
)

func TestInlinePolicyValidation(t *testing.T) {
	step := func(next ...string) Step[int] {
		return Step[int]{ReplaySafe: true, Next: next, Run: func(_ context.Context, _ StepContext, n int) (Outcome[int], error) {
			return Continue(n + 1), nil
		}}
	}
	spec := Spec[int, int]{Codec: recordcodec.RecordOptions{}, Name: "policy", Version: "1", Start: "a", MaxInlineSteps: 4,
		Result: func(n int) int { return n }, Steps: map[string]Step[int]{"a": step("b"), "b": step("c"), "c": step()}}
	for _, proposal := range []InlineProposal{
		{MaxInlineSteps: 5}, {MaxInlineSteps: -1}, {Checkpoints: []CheckpointEdge{{From: "a", To: "c"}}},
	} {
		spec.InlinePolicy = func(ExecutionPlan) (InlineProposal, error) { return proposal, nil }
		if _, err := Build(spec); err == nil {
			t.Fatalf("accepted invalid proposal: %+v", proposal)
		}
	}
	cause := errors.New("policy failure")
	spec.InlinePolicy = func(ExecutionPlan) (InlineProposal, error) { return InlineProposal{}, cause }
	if _, err := Build(spec); !errors.Is(err, cause) {
		t.Fatalf("lost policy error: %v", err)
	}
	spec.InlinePolicy = func(view ExecutionPlan) (InlineProposal, error) {
		view.Edges[0].InlineEligible = false
		return InlineProposal{Checkpoints: []CheckpointEdge{{From: "b", To: "c"}}}, nil
	}
	p, err := Build(spec)
	if err != nil {
		t.Fatal(err)
	}
	h, err := p.Handler(nil)
	if err != nil {
		t.Fatal(err)
	}
	out, err := h(context.Background(), queue.Job{Kind: p.Kind("a"), Payload: []byte("0")})
	if err != nil || out.Next != p.Kind("c") || out.Complete {
		t.Fatalf("policy not applied or view mutated runtime: %+v err=%v", out, err)
	}
}
