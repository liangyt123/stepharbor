package workflow

import (
	"context"
	"testing"
	"time"

	recordcodec "github.com/liangyt123/stepharbor/plugins/codec/record"
	"github.com/liangyt123/stepharbor/src/queue"
)

func TestCallbackKeyVisitAndRetry(t *testing.T) {
	var keys []string
	plan, err := Build(Spec[int, int]{Codec: recordcodec.RecordOptions{}, Name: "demo", Version: "1", Start: "review", Result: func(n int) int { return n },
		Steps: map[string]Step[int]{"review": {Next: []string{"review"}, Async: &Async[int]{
			Start: func(_ context.Context, _ StepContext, _ int, key string) error { keys = append(keys, key); return nil },
			OnEvent: func(_ context.Context, _ StepContext, n int, _ []byte) (Outcome[int], error) {
				return Continue(n + 1), nil
			},
			OnTimeout: func(_ context.Context, _ StepContext, n int) (Outcome[int], error) { return Complete(n), nil },
			Timeout:   time.Minute,
		}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	h, err := plan.Handler(pendingEvents{})
	if err != nil {
		t.Fatal(err)
	}
	job := queue.Job{ID: "job", Kind: "demo.review", Payload: []byte("0"), Attempt: 1}
	for _, tc := range []struct {
		generation      uint64
		attempt, replay int
	}{
		{0, 1, 0}, {0, 2, 0}, {1, 1, 0}, {1, 1, 1},
	} {
		job.Generation, job.Attempt, job.ReplayCount = tc.generation, tc.attempt, tc.replay
		out, err := h(context.Background(), job)
		if err != nil || out.Wait == nil {
			t.Fatalf("wait=%+v err=%v", out.Wait, err)
		}
		if out.Wait.Key != keys[len(keys)-1] {
			t.Fatal("wait differs from start key")
		}
	}
	if keys[0] != keys[1] || keys[0] == keys[2] || keys[2] == keys[3] {
		t.Fatalf("incorrect callback keys: %v", keys)
	}
}
