package gorm

import (
	"context"
	"testing"
	"time"

	"github.com/liangyt123/stepharbor/internal/scenariotest"
	"github.com/liangyt123/stepharbor/src/queue"
)

func TestPortableClaimOrdering(t *testing.T) {
	for _, backend := range []string{"sqlite", "postgres", "mysql"} {
		t.Run(backend, func(t *testing.T) {
			db := scenariotest.Open(t, backend, "portable_claim_jobs", "portable_claim_events", "portable_claim_results")
			s := Store{DB: db, Tables: queue.TableNames{Jobs: "portable_claim_jobs", Events: "portable_claim_events", Results: "portable_claim_results"}}
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			if err := s.EnsureTables(ctx); err != nil {
				t.Fatal(err)
			}
			now := time.Now().UTC()
			if err := s.Transact(ctx, func(tx queue.Transaction) error {
				for _, j := range []queue.Job{
					{ID: "b", Kind: "test.a", Version: "1", Subject: "test", Payload: []byte("b"), ReadyAt: now.Add(-time.Second)},
					{ID: "a", Kind: "test.a", Version: "1", Subject: "test", Payload: []byte("a"), ReadyAt: now.Add(-time.Second)},
					{ID: "future", Kind: "test.a", Version: "1", Subject: "test", Payload: []byte("future"), ReadyAt: now.Add(time.Hour)},
					{ID: "other", Kind: "other.a", Version: "1", Subject: "test", Payload: []byte("other"), ReadyAt: now},
				} {
					if err := s.Enqueue(ctx, tx, j); err != nil {
						return err
					}
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			jobs, err := s.Claim(ctx, "test.*", "1", 2, time.Minute)
			if err != nil || len(jobs) != 2 || jobs[0].ID != "a" || jobs[1].ID != "b" {
				t.Fatalf("claim=%v err=%v", jobs, err)
			}
			for _, job := range jobs {
				if job.Fence != 1 || job.Attempt != 1 || string(job.Payload) != job.ID {
					t.Fatal(job)
				}
			}
			if err := db.Table(s.Tables.Jobs).Where("id = ?", "b").Update("lease_until", now.Add(-time.Second)).Error; err != nil {
				t.Fatal(err)
			}
			again, err := s.Claim(ctx, "test.*", "1", 2, time.Minute)
			if err != nil || len(again) != 1 || again[0].ID != "b" || again[0].Fence != 2 || again[0].Attempt != 2 {
				t.Fatalf("reclaim=%v err=%v", again, err)
			}
		})
	}
}
