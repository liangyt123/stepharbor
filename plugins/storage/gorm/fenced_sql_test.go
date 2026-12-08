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

// Existing batch tests exercise binary CASE values, stale fences, result
// conflicts and effects. Check the direct binder with a quoted table and
// user-supplied text that must never be interpolated.
func TestDirectFencedSQLParameters(t *testing.T) {
	for _, backend := range []string{"sqlite", "postgres", "mysql"} {
		t.Run(backend, func(t *testing.T) {
			db := scenariotest.Open(t, backend, "direct_jobs", "direct_events", "direct_results")
			s := Store{DB: db, Tables: queue.TableNames{Jobs: "direct_jobs", Events: "direct_events", Results: "direct_results"}}
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			if err := s.EnsureTables(ctx); err != nil {
				t.Fatal(err)
			}
			id := "j' OR 1=1 --"
			if err := s.Transact(ctx, func(tx queue.Transaction) error {
				return s.Enqueue(ctx, tx, queue.Job{ID: id, Kind: "start", Version: "1", Subject: "test", Payload: []byte{0, 255}, ReadyAt: time.Now()})
			}); err != nil {
				t.Fatal(err)
			}
			jobs, err := s.Claim(ctx, "start", "1", 1, time.Minute)
			if err != nil || len(jobs) != 1 {
				t.Fatalf("jobs=%d err=%v", len(jobs), err)
			}
			next, err := s.Advance(ctx, jobs[0], queue.Transition{Next: "next'quoted", KeepPayload: true, Payload: jobs[0].Payload}, time.Minute)
			if err != nil || next.Kind != "next'quoted" {
				t.Fatalf("next=%+v err=%v", next, err)
			}
			if err := s.Renew(ctx, next, time.Minute); err != nil {
				t.Fatal(err)
			}
			now := time.Now().UTC()
			for range 2 {
				if err := renewFenced(db.WithContext(ctx), s.Tables.Jobs, next, time.Minute, now); err != nil {
					t.Fatal(err)
				}
			}
			stale := next
			stale.Fence++
			if err := renewFenced(db.WithContext(ctx), s.Tables.Jobs, stale, time.Minute, now); !errors.Is(err, queue.ErrLeaseLost) {
				t.Fatalf("stale renewal: %v", err)
			}
			if err := s.Apply(ctx, next, queue.Transition{Complete: true, Result: []byte(`"ok"`)}); err != nil {
				t.Fatal(err)
			}
			var result string
			if err := s.LoadResult(ctx, id, &result, recordcodec.UnmarshalRecord); err != nil || result != "ok" {
				t.Fatalf("result=%s err=%v", result, err)
			}
		})
	}
}
