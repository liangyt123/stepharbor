package gorm

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/liangyt123/stepharbor/internal/scenariotest"
	"github.com/liangyt123/stepharbor/src/queue"
	"gorm.io/gorm"
)

func TestDurableContinuation(t *testing.T) {
	for _, backend := range []string{"sqlite", "postgres", "mysql"} {
		t.Run(backend, func(t *testing.T) {
			db := scenariotest.Open(t, backend, "advance_jobs", "advance_events", "advance_results", "advance_effects")
			s := Store{DB: db, Tables: queue.TableNames{Jobs: "advance_jobs", Events: "advance_events", Results: "advance_results"}}
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			if err := s.EnsureTables(ctx); err != nil {
				t.Fatal(err)
			}
			if err := db.Exec("CREATE TABLE advance_effects (id VARCHAR(64) PRIMARY KEY)").Error; err != nil {
				t.Fatal(err)
			}
			if err := s.Transact(ctx, func(tx queue.Transaction) error {
				return s.Enqueue(ctx, tx, queue.Job{ID: "job", Kind: "test.a", Version: "1", Subject: "test", Payload: []byte("first"), ReadyAt: time.Now()})
			}); err != nil {
				t.Fatal(err)
			}
			jobs, err := s.Claim(ctx, "test.*", "1", 1, time.Minute)
			if err != nil || len(jobs) != 1 {
				t.Fatalf("claim=%v err=%v", jobs, err)
			}
			old := jobs[0]
			change := queue.Transition{Next: "test.b", Payload: []byte("second"), Effect: func(tx queue.Transaction) error {
				return tx.(*gorm.DB).Exec("INSERT INTO advance_effects (id) VALUES (?)", "effect").Error
			}}
			next, err := s.Advance(ctx, old, change, time.Minute)
			if err != nil || next.Kind != "test.b" || next.Fence != old.Fence+2 || next.Generation != 1 || next.Attempt != 1 || string(next.Payload) != "second" {
				t.Fatalf("next=%+v err=%v", next, err)
			}
			if err := s.Apply(ctx, old, queue.Transition{Complete: true}); !errors.Is(err, queue.ErrLeaseLost) {
				t.Fatalf("stale lease accepted: %v", err)
			}
			other, err := s.Claim(ctx, "test.*", "1", 1, time.Minute)
			if err != nil || len(other) != 0 {
				t.Fatalf("continuation released early: %v %v", other, err)
			}
			rollback := errors.New("effect failure")
			_, err = s.Advance(ctx, next, queue.Transition{Next: "test.c", Payload: []byte("wrong"), Effect: func(tx queue.Transaction) error {
				if err := tx.(*gorm.DB).Exec("INSERT INTO advance_effects (id) VALUES (?)", "rolled-back").Error; err != nil {
					return err
				}
				return rollback
			}}, time.Minute)
			if !errors.Is(err, rollback) {
				t.Fatal(err)
			}
			var count int64
			if err := db.Table("advance_effects").Count(&count).Error; err != nil || count != 1 {
				t.Fatalf("effects=%d err=%v", count, err)
			}
			// Simulate a dead worker by expiring its lease. A new worker must
			// reclaim the durable second checkpoint, not rerun the first.
			if err := db.Table(s.Tables.Jobs).Where("id = ?", "job").Update("lease_until", time.Now().UTC().Add(-time.Second)).Error; err != nil {
				t.Fatal(err)
			}
			reclaimed, err := s.Claim(ctx, "test.*", "1", 1, time.Minute)
			if err != nil || len(reclaimed) != 1 || reclaimed[0].Kind != "test.b" || string(reclaimed[0].Payload) != "second" || reclaimed[0].Attempt != 2 || reclaimed[0].Generation != 1 {
				t.Fatalf("reclaim=%+v err=%v", reclaimed, err)
			}
			if err := s.Apply(ctx, reclaimed[0], queue.Transition{Complete: true, Result: []byte(`"ok"`)}); err != nil {
				t.Fatal(err)
			}
		})
	}
}
