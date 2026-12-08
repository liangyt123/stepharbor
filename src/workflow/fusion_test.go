package workflow

import (
	"context"
	"errors"
	"reflect"
	"testing"

	codec "github.com/liangyt123/stepharbor/plugins/codec/record"
	"github.com/liangyt123/stepharbor/src/queue"
)

func TestComputeFlowFusion(t *testing.T) {
	add := func(_ context.Context, n int) (int, error) { return n + 1, nil }
	p, err := Flow(codec.RecordOptions{}, "compute", "1", func(n int) int { return n },
		Transform("load", add),
		Compute("a", add),
		Compute("b", add),
		Compute("c", add),
		Transform("save", add),
	)
	if err != nil {
		t.Fatal(err)
	}
	want := []ExecutionEdge{{"a", "b", true}, {"b", "c", true}, {"c", "save", false}, {"load", "a", false}}
	if got := p.ExecutionPlan().Edges; !reflect.DeepEqual(got, want) {
		t.Fatalf("edges=%v want=%v", got, want)
	}
	p.ExecutionPlan().Edges[0].From = "modified"
	if !reflect.DeepEqual(p.ExecutionPlan().Edges, want) {
		t.Fatal("caller mutated the plan")
	}
	h, err := p.Handler(nil)
	if err != nil {
		t.Fatal(err)
	}
	job := queue.Job{Kind: p.Kind("load"), Payload: []byte("0")}
	for _, next := range []string{"a", "save", ""} {
		out, err := h(context.Background(), job)
		if err != nil || out.Complete != (next == "") || (next != "" && out.Next != p.Kind(next)) {
			t.Fatalf("transition=%+v next=%s err=%v", out, next, err)
		}
		if out.Complete {
			var result int
			if err := codec.UnmarshalRecord(out.Result, &result); err != nil || result != 5 {
				t.Fatalf("result=%d err=%v", result, err)
			}
		}
		job.Kind, job.Payload = out.Next, out.Payload
	}
}

func TestFusionGraphBoundaries(t *testing.T) {
	step := func(next ...string) Step[int] {
		return Step[int]{ReplaySafe: true, Next: next, Run: func(_ context.Context, _ StepContext, n int) (Outcome[int], error) {
			return Continue(n + 1), nil
		}}
	}
	p, err := Build(Spec[int, int]{Codec: codec.RecordOptions{}, Name: "graph", Version: "1", Start: "start",
		Result: func(n int) int { return n }, MaxInlineSteps: 2,
		Steps: map[string]Step[int]{
			"start": step("branch"), "branch": step("left", "right"),
			"left": step("join"), "right": step("join"),
			"join": step("x"), "x": step("y"), "y": step("start"),
		}})
	if err != nil {
		t.Fatal(err)
	}
	// Preserve legacy permission on forks, joins and cycles; do not
	// speculate about which outgoing edge will actually be selected.
	plan := p.ExecutionPlan()
	if plan.MaxInlineSteps != 2 || len(plan.Edges) != 8 {
		t.Fatalf("plan=%+v", plan)
	}
	for _, edge := range plan.Edges {
		if !edge.InlineEligible {
			t.Fatalf("legacy permission lost: %+v", edge)
		}
	}
}

func TestComputeRetryAndDisable(t *testing.T) {
	fail := true
	transient := errors.New("transient")
	calls := 0
	p, err := Flow(codec.RecordOptions{}, "retry", "1", func(n int) int { return n },
		Compute("a", func(_ context.Context, n int) (int, error) {
			calls++
			return n + 1, nil
		}),
		Compute("b", func(_ context.Context, n int) (int, error) {
			if fail {
				return 0, transient
			}
			return n + 1, nil
		}),
	)
	if err != nil {
		t.Fatal(err)
	}
	h, err := p.Handler(nil)
	if err != nil {
		t.Fatal(err)
	}
	job := queue.Job{Kind: p.Kind("a"), Payload: []byte("0")}
	if _, err := h(context.Background(), job); !errors.Is(err, transient) {
		t.Fatalf("err=%v", err)
	}
	fail = false
	out, err := h(context.Background(), job)
	var value int
	if err != nil || !out.Complete || codec.UnmarshalRecord(out.Result, &value) != nil || value != 2 || calls != 2 {
		t.Fatalf("result=%d calls=%d err=%v", value, calls, err)
	}
	disabled, err := inlinePlan(1, true)
	if err != nil {
		t.Fatal(err)
	}
	for _, edge := range disabled.ExecutionPlan().Edges {
		if edge.InlineEligible {
			t.Fatal("disabled fusion reported eligible edge")
		}
	}
}
