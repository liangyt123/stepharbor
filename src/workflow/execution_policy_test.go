package workflow

import (
	"context"
	"testing"

	recordcodec "github.com/liangyt123/stepharbor/plugins/codec/record"
	"github.com/liangyt123/stepharbor/src/queue"
)

func TestCompiledInlineMatchesLegacyPolicy(t *testing.T) {
	// Exhaust every replay-safe declaration for a graph containing forks,
	// converging edges and a cycle. Non-edges must never be authorized.
	names := []string{"a", "b", "c", "d"}
	graph := [][]string{{"b", "c"}, {"d"}, {"d"}, {"a"}}
	for mask := 0; mask < 16; mask++ {
		for _, limit := range []int{1, 2, 8, 64} {
			steps := make(map[string]Step[int])
			for i, name := range names {
				steps[name] = Step[int]{ReplaySafe: mask&(1<<i) != 0, Next: graph[i],
					Run: func(_ context.Context, _ StepContext, n int) (Outcome[int], error) { return Continue(n), nil }}
			}
			p, err := Build(Spec[int, int]{Codec: recordcodec.RecordOptions{}, Name: "policy", Version: "1", Start: "a", Steps: steps,
				Result: func(n int) int { return n }, MaxInlineSteps: limit})
			if err != nil {
				t.Fatal(err)
			}
			for _, from := range names {
				for _, to := range names {
					declared := false
					for _, next := range steps[from].Next {
						declared = declared || next == to
					}
					want := declared && limit > 1 && steps[from].ReplaySafe && steps[to].ReplaySafe
					if got := p.execution.canInline(from, to); got != want {
						t.Fatalf("mask=%d limit=%d edge=%s->%s got=%v want=%v", mask, limit, from, to, got, want)
					}
				}
			}
		}
	}
}

func TestExecutionSnapshotCannotChangeRuntime(t *testing.T) {
	p, err := inlinePlan(8, true)
	if err != nil {
		t.Fatal(err)
	}
	snapshot := p.ExecutionPlan()
	snapshot.MaxInlineSteps = 1
	for i := range snapshot.Edges {
		snapshot.Edges[i].InlineEligible = false
	}
	h, err := p.Handler(nil)
	if err != nil {
		t.Fatal(err)
	}
	out, err := h(context.Background(), queue.Job{Kind: p.Kind("s0"), Payload: []byte("0")})
	if err != nil || !out.Complete {
		t.Fatalf("snapshot changed runtime: %+v err=%v", out, err)
	}
}
