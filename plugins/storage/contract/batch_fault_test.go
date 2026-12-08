package queue_test

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/liangyt123/stepharbor/internal/faulttest"
	recordcodec "github.com/liangyt123/stepharbor/plugins/codec/record"
	"github.com/liangyt123/stepharbor/src/queue"
)

func TestBatchFaultRecovery(t *testing.T) {
	for _, backend := range []string{"sqlite", "postgres", "mysql", "redis"} {
		t.Run(backend, func(t *testing.T) {
			base := openContractStore(t, backend)
			store, ok := faulttest.NewBatch(base)
			if !ok {
				t.Fatal("missing batch support")
			}
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			requireOK(t, base.Transact(ctx, func(tx queue.Transaction) error {
				for i := range 4 {
					if err := base.Enqueue(ctx, tx, queue.Job{ID: fmt.Sprint(i), Kind: "batch.run", Version: "1", Subject: "test", Payload: []byte("{}"), ReadyAt: time.Now().UTC()}); err != nil {
						return err
					}
				}
				return nil
			}))
			jobs, err := base.Claim(ctx, "batch.run", "1", 4, time.Minute)
			requireOK(t, err)
			if len(jobs) != 4 {
				t.Fatal(jobs)
			}
			items := make([]queue.ApplyItem, len(jobs))
			for i, job := range jobs {
				items[i] = queue.ApplyItem{Job: job, Transition: queue.Transition{Complete: true, Result: []byte(`"done"`)}}
			}
			cause := errors.New("batch unavailable")
			store.Add(faulttest.ApplyBatch, faulttest.Fault{Err: cause})
			results := store.ApplyBatch(ctx, items)
			if len(results) != len(items) {
				t.Fatal(results)
			}
			for _, err := range results {
				if !errors.Is(err, cause) {
					t.Fatal(err)
				}
			}
			for _, job := range jobs {
				requireOK(t, base.Renew(ctx, job, time.Minute))
			}
			for _, err := range store.ApplyBatch(ctx, items) {
				requireOK(t, err)
			}
			for _, job := range jobs {
				var got string
				requireOK(t, base.LoadResult(ctx, job.ID, &got, recordcodec.UnmarshalRecord))
				if got != "done" {
					t.Fatal(got)
				}
			}
		})
	}
}
