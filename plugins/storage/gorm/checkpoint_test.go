package gorm

import (
	"bytes"
	"context"
	"testing"
	"time"

	"github.com/liangyt123/stepharbor/internal/scenariotest"
	"github.com/liangyt123/stepharbor/src/queue"
)

func TestKeepCheckpoint(t *testing.T) {
	for _, backend := range []string{"sqlite", "postgres", "mysql"} {
		t.Run(backend, func(t *testing.T) {
			db := scenariotest.Open(t, backend, "keep_jobs", "keep_events", "keep_results")
			s := Store{DB: db, Tables: queue.TableNames{Jobs: "keep_jobs", Events: "keep_events", Results: "keep_results"}}
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			if err := s.EnsureTables(ctx); err != nil {
				t.Fatal(err)
			}
			payload := bytes.Repeat([]byte{1, 2, 3, 4}, 16384)
			if err := s.Transact(ctx, func(tx queue.Transaction) error {
				return s.Enqueue(ctx, tx, queue.Job{ID: "keep", Kind: "a", Version: "1", Subject: "test", Payload: payload, ReadyAt: time.Now()})
			}); err != nil {
				t.Fatal(err)
			}
			claim := func(kind string) queue.Job {
				j, err := s.Claim(ctx, kind, "1", 1, time.Minute)
				if err != nil || len(j) != 1 || !bytes.Equal(j[0].Payload, payload) {
					t.Fatalf("claim kind=%s len=%d err=%v", kind, len(j), err)
				}
				return j[0]
			}
			j := claim("a")
			if err := s.Apply(ctx, j, queue.Transition{Next: "b", KeepPayload: true, Payload: j.Payload}); err != nil {
				t.Fatal(err)
			}
			j = claim("b")
			j, err := s.Advance(ctx, j, queue.Transition{Next: "c", KeepPayload: true, Payload: j.Payload}, time.Minute)
			if err != nil || !bytes.Equal(j.Payload, payload) {
				t.Fatalf("advance err=%v", err)
			}
			errs := s.ApplyBatch(ctx, []queue.ApplyItem{{Job: j, Transition: queue.Transition{Next: "d", KeepPayload: true, Payload: j.Payload}}})
			if len(errs) != 1 || errs[0] != nil {
				t.Fatal(errs)
			}
			j = claim("d")
			deadline := time.Now().Add(-time.Second)
			if err := s.Apply(ctx, j, queue.Transition{Wait: &queue.Wait{Key: "wait", Deadline: deadline}, KeepPayload: true, Payload: j.Payload}); err != nil {
				t.Fatal(err)
			}
			claim("d")
		})
	}
}
