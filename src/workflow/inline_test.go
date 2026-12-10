package workflow

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	codec "github.com/liangyt123/stepharbor/plugins/codec/record"
	"github.com/liangyt123/stepharbor/src/queue"
)

func inlinePlan(limit int, safe bool) (*Plan[int, int], error) {
	steps := map[string]Step[int]{}
	for i := 0; i < 8; i++ {
		step := Step[int]{ReplaySafe: safe, Run: func(_ context.Context, _ StepContext, n int) (Outcome[int], error) {
			return Continue(n + 1), nil
		}}
		if i < 7 {
			step.Next = []string{fmt.Sprintf("s%d", i+1)}
		}
		steps[fmt.Sprintf("s%d", i)] = step
	}
	return Build(Spec[int, int]{Codec: codec.RecordOptions{}, Name: "inline", Version: "1", Start: "s0", Steps: steps,
		Result: func(n int) int { return n }, MaxInlineSteps: limit})
}

func TestInlineSteps(t *testing.T) {
	for _, tc := range []struct {
		limit, claims int
		safe          bool
	}{{0, 1, true}, {3, 3, true}, {1, 8, true}, {0, 8, false}} {
		plan, err := inlinePlan(tc.limit, tc.safe)
		if err != nil {
			t.Fatal(err)
		}
		handler, err := plan.Handler(nil)
		if err != nil {
			t.Fatal(err)
		}
		job := queue.Job{ID: "job", Kind: "inline.s0", Payload: []byte("0")}
		for i := 1; i <= tc.claims; i++ {
			out, err := handler(context.Background(), job)
			if err != nil {
				t.Fatal(err)
			}
			if out.Complete != (i == tc.claims) {
				t.Fatalf("unexpected completion: case %+v, claim %d", tc, i)
			}
			if out.Complete {
				var result int
				if err := codec.UnmarshalRecord(out.Result, &result); err != nil || result != 8 {
					t.Fatalf("result %d, error %v", result, err)
				}
			}
			job.Kind, job.Payload = out.Next, out.Payload
		}
	}
}

func TestReplaySafeEntryHonorsPlanBoundaries(t *testing.T) {
	for _, tc := range []struct {
		name                 string
		limit                int
		startSafe, entrySafe bool
		wantInline           bool
	}{
		{"both replay safe", 2, true, true, true},
		{"checkpoint entry", 2, true, false, false},
		{"checkpoint start", 2, false, true, false},
		{"inline disabled", 1, true, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			plan, err := Build(Spec[int, int]{
				Codec: codec.RecordOptions{}, Name: "original", Version: "1", Start: "child",
				Result: func(n int) int { return n }, MaxInlineSteps: tc.limit,
				Steps: map[string]Step[int]{"child": {ReplaySafe: tc.startSafe, Run: func(_ context.Context, _ StepContext, n int) (Outcome[int], error) {
					return Complete(n * 2), nil
				}}},
			})
			if err != nil {
				t.Fatal(err)
			}
			bind := plan.WithEntry
			if tc.entrySafe {
				bind = plan.WithReplaySafeEntry
			}
			bound, err := bind("bound", "1", "load", func(_ context.Context, _ StepContext, n int) (Outcome[int], error) {
				return Continue(n + 1), nil
			})
			if err != nil {
				t.Fatal(err)
			}
			h, err := bound.Handler(nil)
			if err != nil {
				t.Fatal(err)
			}
			out, err := h(context.Background(), queue.Job{Kind: "bound.load", Payload: []byte("3")})
			if err != nil || out.Complete != tc.wantInline {
				t.Fatalf("unexpected transition: %+v, err=%v", out, err)
			}
			if tc.wantInline {
				var value int
				if err := codec.UnmarshalRecord(out.Result, &value); err != nil || value != 8 {
					t.Fatalf("result=%d, err=%v", value, err)
				}
			} else {
				var value int
				if err := codec.UnmarshalRecord(out.Payload, &value); out.Next != "bound.child" || err != nil || value != 4 {
					t.Fatalf("expected persisted parent state: transition=%+v, value=%d, err=%v", out, value, err)
				}
			}
			if plan.execution.canInline("load", "child") || len(plan.ExecutionPlan().Edges) != 0 {
				t.Fatal("binding modified the original plan")
			}
		})
	}
}

func TestInlineStopsAtEffectAndUnsafeStep(t *testing.T) {
	for _, effect := range []bool{false, true} {
		calls := 0
		plan, err := Build(Spec[int, int]{Codec: codec.RecordOptions{}, Name: "inline", Version: "1", Start: "a", Result: func(n int) int { return n },
			Steps: map[string]Step[int]{
				"a": {ReplaySafe: true, Next: []string{"b"}, Run: func(_ context.Context, _ StepContext, n int) (Outcome[int], error) {
					out := Continue(n + 1)
					if effect {
						out.Effect = func(queue.Transaction) error { return nil }
					}
					return out, nil
				}},
				"b": {ReplaySafe: effect, Run: func(_ context.Context, _ StepContext, n int) (Outcome[int], error) {
					calls++
					return Complete(n + 1), nil
				}},
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		handler, err := plan.Handler(nil)
		if err != nil {
			t.Fatal(err)
		}
		out, err := handler(context.Background(), queue.Job{Kind: "inline.a", Payload: []byte("0")})
		if err != nil || out.Next != "inline.b" || calls != 0 || (out.Effect != nil) != effect {
			t.Fatalf("crossed durable boundary: %+v, calls=%d, err=%v", out, calls, err)
		}
	}
}

func TestInlineFailureReplaysFromCheckpoint(t *testing.T) {
	transient := errors.New("transient")
	fail := true
	firstCalls := 0
	plan, err := Build(Spec[int, int]{Codec: codec.RecordOptions{}, Name: "inline", Version: "1", Start: "a", Result: func(n int) int { return n },
		Steps: map[string]Step[int]{
			"a": {ReplaySafe: true, Next: []string{"b"}, Run: func(_ context.Context, _ StepContext, n int) (Outcome[int], error) {
				firstCalls++
				return Continue(n + 1), nil
			}},
			"b": {ReplaySafe: true, Run: func(_ context.Context, _ StepContext, n int) (Outcome[int], error) {
				if fail {
					return Outcome[int]{}, transient
				}
				return Complete(n + 1), nil
			}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	handler, err := plan.Handler(nil)
	if err != nil {
		t.Fatal(err)
	}
	job := queue.Job{Kind: "inline.a", Payload: []byte("0")}
	if _, err := handler(context.Background(), job); !errors.Is(err, transient) {
		t.Fatal(err)
	}
	fail = false
	out, err := handler(context.Background(), job)
	if err != nil {
		t.Fatal(err)
	}
	var result int
	if err := codec.UnmarshalRecord(out.Result, &result); err != nil || result != 2 || firstCalls != 2 {
		t.Fatalf("retry result=%d calls=%d err=%v", result, firstCalls, err)
	}
}

func TestAsyncCannotBeInline(t *testing.T) {
	_, err := Build(Spec[int, int]{Codec: codec.RecordOptions{}, Name: "inline", Version: "1", Start: "a", Result: func(n int) int { return n },
		Steps: map[string]Step[int]{"a": {ReplaySafe: true, Async: &Async[int]{
			Start:     func(context.Context, StepContext, int, string) error { return nil },
			OnEvent:   func(context.Context, StepContext, int, []byte) (Outcome[int], error) { return Complete(0), nil },
			OnTimeout: func(context.Context, StepContext, int) (Outcome[int], error) { return Complete(0), nil },
			Timeout:   time.Second,
		}}},
	})
	if err == nil {
		t.Fatal("async inline accepted")
	}
}

func BenchmarkInlineSteps(b *testing.B) {
	for _, limit := range []int{1, 8} {
		b.Run(fmt.Sprintf("limit-%d", limit), func(b *testing.B) {
			plan, err := inlinePlan(limit, true)
			if err != nil {
				b.Fatal(err)
			}
			handler, err := plan.Handler(nil)
			if err != nil {
				b.Fatal(err)
			}
			payload, err := (codec.RecordOptions{}).Marshal(0)
			if err != nil {
				b.Fatal(err)
			}
			ctx := context.Background()
			b.ReportAllocs()
			b.ResetTimer()
			b.ReportMetric(float64(8/limit), "claims/workflow")
			for i := 0; i < b.N; i++ {
				job := queue.Job{Kind: "inline.s0", Payload: payload}
				for {
					out, err := handler(ctx, job)
					if err != nil {
						b.Fatal(err)
					}
					if out.Complete {
						break
					}
					job.Kind, job.Payload = out.Next, out.Payload
				}
			}
		})
	}
}
