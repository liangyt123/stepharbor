package queue_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/liangyt123/stepharbor/internal/faulttest"
	recordcodec "github.com/liangyt123/stepharbor/plugins/codec/record"
	"github.com/liangyt123/stepharbor/src/queue"
)

func TestInjectedPersistenceRecovery(t *testing.T) {
	for _, backend := range []string{"sqlite", "postgres", "mysql", "redis"} {
		t.Run(backend, func(t *testing.T) {
			base := openContractStore(t, backend)
			store := faulttest.New(base)
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			cause := errors.New("injected storage outage")
			requireOK(t, store.Transact(ctx, func(tx queue.Transaction) error {
				return store.Enqueue(ctx, tx, queue.Job{ID: "fault-recovery", Kind: "fault.run", Version: "1", Subject: "test", Payload: []byte("{}"), ReadyAt: time.Now().UTC()})
			}))
			store.Add(faulttest.Claim, faulttest.Fault{Err: cause})
			if _, err := store.Claim(ctx, "fault.run", "1", 1, time.Minute); !errors.Is(err, cause) {
				t.Fatalf("claim fault=%v", err)
			}
			jobs, err := store.Claim(ctx, "fault.run", "1", 1, time.Minute)
			requireOK(t, err)
			if len(jobs) != 1 {
				t.Fatalf("claim recovery: %v", jobs)
			}
			job := jobs[0]
			tr := queue.Transition{Complete: true, Result: []byte(`"done"`)}
			store.Add(faulttest.Apply, faulttest.Fault{JobID: job.ID, Err: cause})
			if err := store.Apply(ctx, job, tr); !errors.Is(err, cause) {
				t.Fatalf("apply fault=%v", err)
			}
			// A pre-commit fault must leave the original lease usable.
			requireOK(t, store.Renew(ctx, job, time.Minute))
			requireOK(t, store.Apply(ctx, job, tr))
			if err := store.Apply(ctx, job, tr); !errors.Is(err, queue.ErrLeaseLost) {
				t.Fatalf("duplicate completion=%v", err)
			}
			var got string
			requireOK(t, base.LoadResult(ctx, job.ID, &got, recordcodec.UnmarshalRecord))
			if got != "done" || store.Stats(faulttest.Apply) != (faulttest.Stats{Calls: 3, Injected: 1}) {
				t.Fatalf("result=%q stats=%+v", got, store.Stats(faulttest.Apply))
			}
		})
	}
}
