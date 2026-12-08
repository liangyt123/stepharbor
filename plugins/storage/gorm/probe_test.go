package gorm

import (
	"context"
	"testing"
	"time"

	"github.com/liangyt123/stepharbor/internal/scenariotest"
	"github.com/liangyt123/stepharbor/src/queue"
)

func TestReadyProbe(t *testing.T) {
	for _, backend := range []string{"sqlite", "postgres", "mysql"} {
		t.Run(backend, func(t *testing.T) {
			db := scenariotest.Open(t, backend, "probe_jobs", "probe_events", "probe_results")
			s := Store{DB: db, Tables: queue.TableNames{Jobs: "probe_jobs", Events: "probe_events", Results: "probe_results"}}
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			if err := s.EnsureTables(ctx); err != nil {
				t.Fatal(err)
			}
			check := func(want bool) {
				t.Helper()
				got, err := s.HasReady(ctx, "probe.*", "1")
				if err != nil || got != want {
					t.Fatalf("probe=%v want=%v err=%v", got, want, err)
				}
			}
			check(false)
			if err := s.Transact(ctx, func(tx queue.Transaction) error {
				return s.Enqueue(ctx, tx, queue.Job{ID: "j", Kind: "probe.a", Version: "1", Subject: "test", Payload: []byte("x"), ReadyAt: time.Now().Add(time.Minute)})
			}); err != nil {
				t.Fatal(err)
			}
			check(false)
			if err := db.Table(s.Tables.Jobs).Where("id = ?", "j").Update("ready_at", time.Now().UTC().Add(-time.Second)).Error; err != nil {
				t.Fatal(err)
			}
			check(true)
			jobs, err := s.Claim(ctx, "probe.*", "1", 1, time.Minute)
			if err != nil || len(jobs) != 1 {
				t.Fatalf("claims=%d err=%v", len(jobs), err)
			}
			check(false)
			if err := db.Table(s.Tables.Jobs).Where("id = ?", "j").Update("lease_until", time.Now().UTC().Add(-time.Second)).Error; err != nil {
				t.Fatal(err)
			}
			check(true)
			jobs, err = s.Claim(ctx, "probe.*", "1", 1, time.Minute)
			if err != nil || len(jobs) != 1 {
				t.Fatalf("reclaims=%d err=%v", len(jobs), err)
			}
			if err := s.Apply(ctx, jobs[0], queue.Transition{Complete: true}); err != nil {
				t.Fatal(err)
			}
			check(false)
		})
	}
}
