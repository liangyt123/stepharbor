package workflow

import (
	"context"
	"fmt"
	"reflect"
	"testing"

	codec "github.com/liangyt123/stepharbor/plugins/codec/record"
	"github.com/liangyt123/stepharbor/src/queue"
)

type equivalenceState struct {
	Value int
	Path  []string
}

func runEquivalence(t *testing.T, seed, limit int, options codec.RecordOptions) (equivalenceState, int) {
	t.Helper()
	steps := map[string]Step[equivalenceState]{}
	for i := 0; i < 6; i++ {
		name := fmt.Sprintf("s%d", i)
		step := Step[equivalenceState]{ReplaySafe: true, Run: func(_ context.Context, _ StepContext, s equivalenceState) (Outcome[equivalenceState], error) {
			s.Value = s.Value*3 + i
			s.Path = append(s.Path, name)
			return Continue(s), nil
		}}
		if i < 5 {
			step.Next = []string{fmt.Sprintf("s%d", i+1)}
		}
		steps[name] = step
	}
	p, err := Build(Spec[equivalenceState, equivalenceState]{Name: "equivalence", Version: "1", Start: "s0", Steps: steps,
		Result: func(s equivalenceState) equivalenceState { return s }, MaxInlineSteps: limit, Codec: options})
	if err != nil {
		t.Fatal(err)
	}
	h, err := p.Handler(nil)
	if err != nil {
		t.Fatal(err)
	}
	payload, err := options.Marshal(equivalenceState{Value: seed})
	if err != nil {
		t.Fatal(err)
	}
	job := queue.Job{Kind: p.Kind("s0"), Payload: payload}
	for claims := 1; claims <= 6; claims++ {
		out, err := h(context.Background(), job)
		if err != nil {
			t.Fatal(err)
		}
		if out.Complete {
			var result equivalenceState
			if err := codec.UnmarshalRecord(out.Result, &result); err != nil {
				t.Fatal(err)
			}
			return result, claims
		}
		job.Kind, job.Payload = out.Next, out.Payload
	}
	t.Fatal("workflow did not terminate")
	return equivalenceState{}, 0
}

func TestFusionEquivalence(t *testing.T) {
	for _, encoding := range []codec.RecordOptions{{}, {Encoding: codec.JSON, Compression: codec.None}} {
		for _, seed := range []int{-17, 0, 23} {
			want, claims := runEquivalence(t, seed, 1, encoding)
			if claims != 6 {
				t.Fatalf("reference claims=%d", claims)
			}
			for _, limit := range []int{2, 3, 8} {
				got, count := runEquivalence(t, seed, limit, encoding)
				if !reflect.DeepEqual(got, want) || count != (6+limit-1)/limit {
					t.Fatalf("seed=%d limit=%d result=%+v want=%+v claims=%d", seed, limit, got, want, count)
				}
			}
		}
	}
}

func TestLegacyBranchAndLoopChaining(t *testing.T) {
	p, err := Build(Spec[int, int]{Codec: codec.RecordOptions{}, Name: "legacy", Version: "1", Start: "a", MaxInlineSteps: 4,
		Result: func(n int) int { return n },
		Steps: map[string]Step[int]{
			"a": {ReplaySafe: true, Next: []string{"a", "b"}, Run: func(_ context.Context, _ StepContext, n int) (Outcome[int], error) {
				if n < 2 {
					return GoTo(n+1, "a"), nil
				}
				return GoTo(n+1, "b"), nil
			}},
			"b": {ReplaySafe: true, Run: func(_ context.Context, _ StepContext, n int) (Outcome[int], error) {
				return Complete(n + 1), nil
			}},
		}})
	if err != nil {
		t.Fatal(err)
	}
	h, err := p.Handler(nil)
	if err != nil {
		t.Fatal(err)
	}
	out, err := h(context.Background(), queue.Job{Kind: p.Kind("a"), Payload: []byte("0")})
	var result int
	if err != nil || !out.Complete || codec.UnmarshalRecord(out.Result, &result) != nil || result != 4 {
		t.Fatalf("legacy execution changed: result=%d err=%v", result, err)
	}
}
