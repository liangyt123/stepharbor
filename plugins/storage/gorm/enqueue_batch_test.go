package gorm

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/liangyt123/stepharbor/internal/scenariotest"
	"github.com/liangyt123/stepharbor/src/queue"
)

func TestPortableBatchEnqueue(t *testing.T) {
	for _, backend := range []string{"sqlite", "postgres", "mysql"} {
		t.Run(backend, func(t *testing.T) {
			db := scenariotest.Open(t, backend, "enqueue_jobs", "enqueue_events", "enqueue_results", "enqueue_outbox")
			s := Store{DB: db, Tables: queue.TableNames{Jobs: "enqueue_jobs", Events: "enqueue_events", Results: "enqueue_results", Outbox: "enqueue_outbox"}, EnableOutbox: true}
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			if err := s.EnsureTables(ctx); err != nil {
				t.Fatal(err)
			}
			jobs := make([]queue.Job, 70)
			for i := range jobs {
				jobs[i] = queue.Job{ID: fmt.Sprintf("j-%03d", i), Kind: "test", Version: "1", Subject: "test", Payload: []byte("state"), ReadyAt: time.Now()}
			}
			submit := func(items []queue.Job) error {
				return s.Transact(ctx, func(tx queue.Transaction) error { return s.EnqueueBatch(ctx, tx, items) })
			}
			if err := submit(jobs); err != nil {
				t.Fatal(err)
			}
			// Failure in a later chunk rolls back earlier job and outbox inserts.
			bad := append([]queue.Job(nil), jobs...)
			for i := range bad {
				bad[i].ID = "new-" + bad[i].ID
			}
			bad[len(bad)-1].ID = jobs[0].ID
			if err := submit(bad); err == nil {
				t.Fatal("duplicate accepted")
			}
			for _, table := range []string{s.Tables.Jobs, s.Tables.Outbox} {
				var count int64
				if err := db.Table(table).Count(&count).Error; err != nil || count != 70 {
					t.Fatalf("%s count=%d err=%v", table, count, err)
				}
			}
			claimed, err := s.Claim(ctx, "test", "1", 100, time.Minute)
			if err != nil || len(claimed) != 70 {
				t.Fatalf("claimed=%d err=%v", len(claimed), err)
			}
			for _, job := range claimed {
				if job.Fence != 1 || string(job.Payload) != "state" {
					t.Fatal(job)
				}
			}
		})
	}
}
