package queue_test

import (
	"context"
	"errors"
	"fmt"
	"math/rand"
	"os"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/liangyt123/stepharbor/internal/faulttest"
	recordcodec "github.com/liangyt123/stepharbor/plugins/codec/record"
	"github.com/liangyt123/stepharbor/src/queue"
	"github.com/liangyt123/stepharbor/src/recovery"
	"github.com/liangyt123/stepharbor/src/worker"
)

func TestWorkerFaultRecovery(t *testing.T) {
	for _, backend := range []string{"sqlite", "postgres", "mysql", "redis"} {
		t.Run(backend, func(t *testing.T) {
			base := openContractStore(t, backend)
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			store := faulttest.New(base)
			cause := errors.New("injected outage")
			store.Add(faulttest.Claim, faulttest.Fault{Err: cause}, faulttest.Fault{Err: cause})
			store.Add(faulttest.Apply, faulttest.Fault{JobID: "before", Err: cause})
			store.Add(faulttest.AfterApply, faulttest.Fault{JobID: "after", Err: cause})
			store.Add(faulttest.Retry, faulttest.Fault{JobID: "retry", Err: cause})
			for _, id := range []string{"before", "after", "retry"} {
				requireOK(t, store.Transact(ctx, func(tx queue.Transaction) error {
					return store.Enqueue(ctx, tx, queue.Job{ID: id, Kind: "chaos.run", Version: "1", Subject: "test", Payload: []byte("{}"), ReadyAt: time.Now().UTC()})
				}))
			}
			var calls atomic.Int64
			var injected atomic.Int64
			w, err := worker.New(worker.Config{
				Store: store, Kind: "chaos.run", Version: "1", Concurrency: 2,
				Lease: 600 * time.Millisecond, Poll: 10 * time.Millisecond, Timeout: 3 * time.Second,
				Recovery: recovery.Policy{MaxAttempts: 5, BaseDelay: 10 * time.Millisecond, MaxDelay: 10 * time.Millisecond},
				OnError: func(err error) {
					if errors.Is(err, cause) {
						injected.Add(1)
					}
				},
				Handler: func(_ context.Context, job queue.Job) (queue.Transition, error) {
					calls.Add(1)
					if job.ID == "retry" && job.Attempt == 1 {
						return queue.Transition{}, cause
					}
					return queue.Transition{Complete: true, Result: []byte(`"ok"`)}, nil
				},
			})
			requireOK(t, err)
			done := make(chan struct{})
			go func() { defer close(done); w.Run(ctx) }()
			defer func() { cancel(); <-done }()
			inspector := base.(queue.JobInspector)
			eventually(t, ctx, func() bool {
				for _, id := range []string{"before", "after", "retry"} {
					status, err := inspector.InspectJob(ctx, id)
					requireOK(t, err)
					if status.State != queue.JobDone {
						return false
					}
				}
				return injected.Load() >= 5
			})
			cancel()
			<-done
			for _, id := range []string{"before", "after", "retry"} {
				var got string
				requireOK(t, base.LoadResult(context.Background(), id, &got, recordcodec.UnmarshalRecord))
				if got != "ok" {
					t.Fatalf("%s result=%q", id, got)
				}
			}
			if calls.Load() != 5 {
				t.Fatalf("handler calls=%d, want 5", calls.Load())
			}
			for op, want := range map[faulttest.Operation]int{faulttest.Claim: 2, faulttest.Apply: 1, faulttest.AfterApply: 1, faulttest.Retry: 1} {
				if got := store.Stats(op).Injected; got != want {
					t.Fatalf("%s faults=%d want=%d", op, got, want)
				}
			}
			t.Logf("RELIABILITY_REPORT backend=%s jobs=3 recovered=3 injected=%d handler_calls=%d", backend, injected.Load(), calls.Load())
		})
	}
}

// A seeded reference model checks a mixture of failed and acknowledged
// transitions. The seed is reported so any failing trace can be reproduced.
func TestSeededFaultModel(t *testing.T) {
	for _, backend := range []string{"sqlite", "postgres", "mysql", "redis"} {
		t.Run(backend, func(t *testing.T) {
			base := openContractStore(t, backend)
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			store := faulttest.New(base)
			cause := errors.New("model fault")
			const seed = 20261206
			rng := rand.New(rand.NewSource(seed))
			t.Logf("fault model seed=%d", seed)
			for i := range 24 {
				id := fmt.Sprintf("model-%d", i)
				requireOK(t, base.Transact(ctx, func(tx queue.Transaction) error {
					return base.Enqueue(ctx, tx, queue.Job{ID: id, Kind: "model.run", Version: "1", Subject: "test", Payload: []byte("{}"), ReadyAt: time.Now().UTC()})
				}))
				jobs, err := base.Claim(ctx, "model.run", "1", 1, time.Minute)
				requireOK(t, err)
				if len(jobs) != 1 || jobs[0].ID != id {
					t.Fatal(jobs)
				}
				job := jobs[0]
				tr := queue.Transition{Complete: true, Result: []byte(strconv.Quote(id))}
				switch rng.Intn(3) {
				case 0:
					store.Add(faulttest.Apply, faulttest.Fault{JobID: id, Err: cause})
					if err := store.Apply(ctx, job, tr); !errors.Is(err, cause) {
						t.Fatal(err)
					}
					status, err := base.(queue.JobInspector).InspectJob(ctx, id)
					requireOK(t, err)
					if status.State != queue.JobRunning {
						t.Fatal(status)
					}
					requireOK(t, store.Apply(ctx, job, tr))
				case 1:
					store.Add(faulttest.AfterApply, faulttest.Fault{JobID: id, Err: cause})
					if err := store.Apply(ctx, job, tr); !errors.Is(err, cause) {
						t.Fatal(err)
					}
				default:
					requireOK(t, store.Apply(ctx, job, tr))
				}
				if err := store.Apply(ctx, job, tr); !errors.Is(err, queue.ErrLeaseLost) {
					t.Fatalf("terminal fence: %v", err)
				}
				var got string
				requireOK(t, base.LoadResult(ctx, id, &got, recordcodec.UnmarshalRecord))
				if got != id {
					t.Fatalf("result=%q expected=%q", got, id)
				}
			}
		})
	}
}

// Opt-in sustained run. Default CI exercises the bounded smoke tests above;
// extended runs use explicit wall-clock budgets and report actual totals.
func TestFaultSoak(t *testing.T) {
	raw := os.Getenv("STEPHARBOR_FAULT_SOAK")
	if raw == "" {
		t.Skip("set STEPHARBOR_FAULT_SOAK to a duration")
	}
	duration, err := time.ParseDuration(raw)
	if err != nil || duration <= 0 {
		t.Fatalf("invalid soak duration %q", raw)
	}
	base := openContractStore(t, "sqlite")
	store := faulttest.New(base)
	cause := errors.New("soak fault")
	ctx, cancel := context.WithTimeout(context.Background(), duration+30*time.Second)
	defer cancel()
	start := time.Now()
	total := 0
	for time.Since(start) < duration {
		id := fmt.Sprintf("soak-%d", total)
		requireOK(t, base.Transact(ctx, func(tx queue.Transaction) error {
			return base.Enqueue(ctx, tx, queue.Job{ID: id, Kind: "soak.run", Version: "1", Subject: "test", Payload: []byte("{}"), ReadyAt: time.Now().UTC()})
		}))
		jobs, err := base.Claim(ctx, "soak.run", "1", 1, time.Minute)
		requireOK(t, err)
		if len(jobs) != 1 || jobs[0].ID != id {
			t.Fatal(jobs)
		}
		tr := queue.Transition{Complete: true, Result: []byte(`"done"`)}
		store.Add(faulttest.Apply, faulttest.Fault{Err: cause})
		if err := store.Apply(ctx, jobs[0], tr); !errors.Is(err, cause) {
			t.Fatal(err)
		}
		requireOK(t, store.Apply(ctx, jobs[0], tr))
		total++
	}
	t.Logf("RELIABILITY_REPORT soak=%s jobs=%d injected=%d", time.Since(start), total, store.Stats(faulttest.Apply).Injected)
}
