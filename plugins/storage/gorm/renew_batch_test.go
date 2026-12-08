package gorm

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/liangyt123/stepharbor/internal/scenariotest"
	"github.com/liangyt123/stepharbor/src/queue"
)

func TestBatchRenewFences(t *testing.T) {
	for _, backend := range []string{"sqlite", "postgres", "mysql"} {
		t.Run(backend, func(t *testing.T) {
			db := scenariotest.Open(t, backend, "renew_jobs", "renew_events", "renew_results")
			s := Store{DB: db, Tables: queue.TableNames{Jobs: "renew_jobs", Events: "renew_events", Results: "renew_results"}}
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			if err := s.EnsureTables(ctx); err != nil {
				t.Fatal(err)
			}
			if err := s.Transact(ctx, func(tx queue.Transaction) error {
				for _, id := range []string{"a", "b", "c"} {
					if err := s.Enqueue(ctx, tx, queue.Job{ID: id, Kind: "renew", Version: "1", Subject: "test", Payload: []byte("state"), ReadyAt: time.Now()}); err != nil {
						return err
					}
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			jobs, err := s.Claim(ctx, "renew", "1", 3, time.Minute)
			if err != nil || len(jobs) != 3 {
				t.Fatalf("jobs=%v err=%v", jobs, err)
			}
			stale := jobs[1]
			stale.Fence++
			if err := db.Table(s.Tables.Jobs).Where("id = ?", jobs[2].ID).Update("lease_until", time.Now().UTC().Add(-time.Second)).Error; err != nil {
				t.Fatal(err)
			}
			errs := s.RenewBatch(ctx, []queue.Job{jobs[0], stale, jobs[2], {ID: "missing", Fence: 1}}, 2*time.Minute)
			if len(errs) != 4 || errs[0] != nil || !errors.Is(errs[1], queue.ErrLeaseLost) || !errors.Is(errs[2], queue.ErrLeaseLost) || !errors.Is(errs[3], queue.ErrLeaseLost) {
				t.Fatalf("renew errors=%v", errs)
			}
			var row jobRow
			if err := db.Table(s.Tables.Jobs).Where("id = ?", jobs[0].ID).Take(&row).Error; err != nil || row.LeaseUntil == nil || !row.LeaseUntil.After(jobs[0].LeaseUntil) || row.Fence != jobs[0].Fence {
				t.Fatalf("row=%+v err=%v", row, err)
			}
			if err := s.Apply(ctx, jobs[0], queue.Transition{Complete: true}); err != nil {
				t.Fatal(err)
			}
		})
	}
}
