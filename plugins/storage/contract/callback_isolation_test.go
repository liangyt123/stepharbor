package queue_test

import (
	"context"
	"errors"
	"testing"
	"time"

	recordcodec "github.com/liangyt123/stepharbor/plugins/codec/record"
	"github.com/liangyt123/stepharbor/src/queue"
	"github.com/liangyt123/stepharbor/src/workflow"
)

// Exercise the real callback inbox across two durable visits. An old
// callback must never finish the next visit, even when delivered late.
func TestCallbackVisitIsolation(t *testing.T) {
	for _, backend := range []string{"sqlite", "postgres", "mysql", "redis"} {
		t.Run(backend, func(t *testing.T) {
			store := openContractStore(t, backend)
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			p, err := workflow.Build(workflow.Spec[int, int]{Codec: recordcodec.RecordOptions{}, Name: "callback", Version: "1", Start: "review", Result: func(n int) int { return n },
				Steps: map[string]workflow.Step[int]{"review": {Next: []string{"review"}, Async: &workflow.Async[int]{
					Start: func(context.Context, workflow.StepContext, int, string) error { return nil },
					OnEvent: func(_ context.Context, _ workflow.StepContext, n int, payload []byte) (workflow.Outcome[int], error) {
						if string(payload) != "accepted" {
							return workflow.Outcome[int]{}, errors.New("unexpected callback payload")
						}
						if n == 0 {
							return workflow.GoTo(1, "review"), nil
						}
						return workflow.Complete(n + 1), nil
					},
					OnTimeout: func(context.Context, workflow.StepContext, int) (workflow.Outcome[int], error) {
						return workflow.Outcome[int]{}, errors.New("unexpected timeout")
					},
					Timeout: time.Minute,
				}}},
			})
			requireOK(t, err)
			requireOK(t, store.Transact(ctx, func(tx queue.Transaction) error {
				return p.Enqueue(ctx, store, tx, "callback-job", "test", 0, time.Now().UTC())
			}))
			h, err := p.Handler(store)
			requireOK(t, err)
			claim := func() queue.Job {
				t.Helper()
				jobs, err := store.Claim(ctx, "callback.review", "1", 1, time.Minute)
				requireOK(t, err)
				if len(jobs) != 1 {
					t.Fatalf("expected one job, got %v", jobs)
				}
				return jobs[0]
			}
			apply := func(j queue.Job) queue.Transition {
				t.Helper()
				out, err := h(ctx, j)
				requireOK(t, err)
				requireOK(t, store.Apply(ctx, j, out))
				return out
			}
			emit := func(key, value string) {
				t.Helper()
				requireOK(t, store.Transact(ctx, func(tx queue.Transaction) error {
					return store.EmitEvent(ctx, tx, "callback-job", key, []byte(value))
				}))
			}
			first := apply(claim())
			if first.Wait == nil {
				t.Fatal("first visit did not wait")
			}
			emit(first.Wait.Key, "accepted")
			next := apply(claim())
			if next.Next != "callback.review" {
				t.Fatalf("unexpected next transition: %+v", next)
			}
			second := apply(claim())
			if second.Wait == nil || second.Wait.Key == first.Wait.Key {
				t.Fatalf("second visit reused callback identity: %+v", second)
			}
			// A duplicate delivery for the previous visit may be rejected
			// or deduplicated by the adapter; it must not wake this visit.
			_ = store.Transact(ctx, func(tx queue.Transaction) error {
				return store.EmitEvent(ctx, tx, "callback-job", first.Wait.Key, []byte("stale"))
			})
			jobs, err := store.Claim(ctx, "callback.review", "1", 1, time.Minute)
			requireOK(t, err)
			if len(jobs) != 0 {
				t.Fatalf("old callback woke new visit: %+v", jobs)
			}
			emit(second.Wait.Key, "accepted")
			lease := claim()
			final := apply(lease)
			if !final.Complete {
				t.Fatalf("valid callback did not finish: %+v", final)
			}
			if err := store.Apply(ctx, lease, final); !errors.Is(err, queue.ErrLeaseLost) {
				t.Fatalf("duplicate completion: %v", err)
			}
			got, err := p.LoadResult(ctx, store, "callback-job")
			requireOK(t, err)
			if got != 2 {
				t.Fatalf("result=%d, want 2", got)
			}
		})
	}
}
