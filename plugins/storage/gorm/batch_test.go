package gorm

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/liangyt123/stepharbor/internal/scenariotest"
	recordcodec "github.com/liangyt123/stepharbor/plugins/codec/record"
	"github.com/liangyt123/stepharbor/src/queue"
)

func TestBatchClaimApply(t *testing.T) {
	for _, backend := range []string{"sqlite", "postgres", "mysql"} {
		t.Run(backend, func(t *testing.T) {
			db := scenariotest.Open(t, backend, "batch_test_jobs", "batch_test_events", "batch_test_results")
			s := Store{DB: db, Tables: queue.TableNames{Jobs: "batch_test_jobs", Events: "batch_test_events", Results: "batch_test_results"}}
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			if err := s.EnsureTables(ctx); err != nil {
				t.Fatal(err)
			}
			if err := s.Transact(ctx, func(tx queue.Transaction) error {
				for _, id := range []string{"a", "b", "c", "d"} {
					if err := s.Enqueue(ctx, tx, queue.Job{ID: id, Kind: "test", Version: "1", Subject: "test", Payload: []byte("old"), ReadyAt: time.Now()}); err != nil {
						return err
					}
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			jobs, err := s.Claim(ctx, "test", "1", 4, time.Minute)
			if err != nil || len(jobs) != 4 {
				t.Fatalf("claims=%v err=%v", jobs, err)
			}
			for _, job := range jobs {
				if job.Fence != 1 || job.Attempt != 1 {
					t.Fatal(job)
				}
			}
			stale := jobs[1]
			stale.Fence++
			items := []queue.ApplyItem{
				{Job: jobs[0], Transition: queue.Transition{Complete: true, Result: []byte(`"done"`)}},
				{Job: stale, Transition: queue.Transition{Complete: true}},
				{Job: jobs[2], Transition: queue.Transition{Next: "next", Payload: []byte("new")}},
				{Job: jobs[3], Transition: queue.Transition{Complete: true, Result: []byte(`"other"`)}},
			}
			errs := s.ApplyBatch(ctx, items)
			if len(errs) != 4 || errs[0] != nil || !errors.Is(errs[1], queue.ErrLeaseLost) || errs[2] != nil || errs[3] != nil {
				t.Fatalf("batch errors: %v", errs)
			}
			var result string
			if err := s.LoadResult(ctx, jobs[0].ID, &result, recordcodec.UnmarshalRecord); err != nil || result != "done" {
				t.Fatalf("result=%s err=%v", result, err)
			}
			if err := s.LoadResult(ctx, jobs[3].ID, &result, recordcodec.UnmarshalRecord); err != nil || result != "other" {
				t.Fatalf("result=%s err=%v", result, err)
			}
			if err := s.Renew(ctx, jobs[1], time.Minute); err != nil {
				t.Fatal(err)
			}
			next, err := s.Claim(ctx, "next", "1", 1, time.Minute)
			if err != nil || len(next) != 1 || string(next[0].Payload) != "new" || next[0].Generation != 1 || next[0].Attempt != 1 {
				t.Fatalf("next=%v err=%v", next, err)
			}
			// Force a result insertion failure; both state updates must roll back.
			if err := db.Table(s.Tables.Results).Create(&resultRow{JobID: jobs[1].ID, Payload: []byte("collision")}).Error; err != nil {
				t.Fatal(err)
			}
			errs = s.ApplyBatch(ctx, []queue.ApplyItem{
				{Job: jobs[1], Transition: queue.Transition{Complete: true, Result: []byte(`"fail"`)}},
				{Job: next[0], Transition: queue.Transition{Complete: true, Result: []byte(`"also rolled back"`)}},
			})
			if errs[0] == nil || errs[1] == nil {
				t.Fatalf("expected atomic rollback, errors=%v", errs)
			}
			if err := s.Renew(ctx, jobs[1], time.Minute); err != nil {
				t.Fatal(err)
			}
			if err := s.Renew(ctx, next[0], time.Minute); err != nil {
				t.Fatal(err)
			}
		})
	}
}
