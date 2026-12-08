package gorm

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/liangyt123/stepharbor/internal/scenariotest"
	"github.com/liangyt123/stepharbor/src/queue"
	"gorm.io/gorm"
)

func TestBatchAdvanceAndEffects(t *testing.T) {
	for _, backend := range []string{"sqlite", "postgres", "mysql"} {
		t.Run(backend, func(t *testing.T) {
			db := scenariotest.Open(t, backend, "advance_jobs", "advance_events", "advance_results", "advance_effects")
			s := Store{DB: db, Tables: queue.TableNames{Jobs: "advance_jobs", Events: "advance_events", Results: "advance_results"}}
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			if err := s.EnsureTables(ctx); err != nil {
				t.Fatal(err)
			}
			type receipt struct {
				ID string `gorm:"primaryKey;size:128"`
			}
			if err := db.Table("advance_effects").AutoMigrate(&receipt{}); err != nil {
				t.Fatal(err)
			}
			jobs := make([]queue.Job, 6)
			for i := range jobs {
				jobs[i] = queue.Job{ID: fmt.Sprint(i), Kind: "a", Version: "1", Subject: "test", Payload: []byte("old"), ReadyAt: time.Now()}
			}
			if err := s.Transact(ctx, func(tx queue.Transaction) error { return s.EnqueueBatch(ctx, tx, jobs) }); err != nil {
				t.Fatal(err)
			}
			jobs, err := s.Claim(ctx, "a", "1", 6, time.Minute)
			if err != nil || len(jobs) != 6 {
				t.Fatalf("claims=%d err=%v", len(jobs), err)
			}
			items := make([]queue.ApplyItem, 6)
			for i, j := range jobs {
				change := queue.Transition{Next: "b", Payload: []byte{0, 255, byte(i)}}
				if i < 2 {
					change.KeepPayload = true
					change.Payload = j.Payload
				}
				items[i] = queue.ApplyItem{Job: j, Transition: change}
			}
			out := s.AdvanceBatch(ctx, items, time.Minute)
			for i, v := range out {
				if v.Err != nil || v.Job.Fence != jobs[i].Fence+2 || v.Job.Generation != 1 || v.Job.Kind != "b" || string(v.Job.Payload) != string(items[i].Transition.Payload) {
					t.Fatalf("item %d: %+v", i, v)
				}
			}
			cause := errors.New("effect fails")
			effect := func(id string, fail bool) func(queue.Transaction) error {
				return func(tx queue.Transaction) error {
					if fail {
						return cause
					}
					return tx.(*gorm.DB).Table("advance_effects").Create(&receipt{ID: id}).Error
				}
			}
			items = []queue.ApplyItem{
				{Job: out[0].Job, Transition: queue.Transition{Next: "c", Payload: []byte("next"), Effect: effect("a", false), BatchEffect: true}},
				{Job: out[1].Job, Transition: queue.Transition{Next: "c", Payload: []byte("next"), Effect: effect("b", true), BatchEffect: true}},
			}
			failed := s.AdvanceBatch(ctx, items, time.Minute)
			for _, v := range failed {
				if !errors.Is(v.Err, cause) || v.Job.ID != "" {
					t.Fatalf("rollback: %+v", v)
				}
			}
			var count int64
			if err := db.Table("advance_effects").Count(&count).Error; err != nil || count != 0 {
				t.Fatalf("receipts=%d err=%v", count, err)
			}
			for _, item := range items {
				if err := s.Renew(ctx, item.Job, time.Minute); err != nil {
					t.Fatal(err)
				}
			}
			stale := out[2].Job
			stale.Fence++
			fallback := s.AdvanceBatch(ctx, []queue.ApplyItem{{Job: out[3].Job, Transition: queue.Transition{Next: "c", Payload: []byte("ok")}}, {Job: stale, Transition: queue.Transition{Next: "c", Payload: []byte("bad")}}}, time.Minute)
			if fallback[0].Err != nil || !errors.Is(fallback[1].Err, queue.ErrLeaseLost) {
				t.Fatal(fallback)
			}
			// Completion effects share rollback too.
			terminal := []queue.ApplyItem{
				{Job: out[4].Job, Transition: queue.Transition{Complete: true, Effect: effect("c", false), BatchEffect: true}},
				{Job: out[5].Job, Transition: queue.Transition{Complete: true, Effect: effect("d", true), BatchEffect: true}},
			}
			for _, err := range s.ApplyBatch(ctx, terminal) {
				if !errors.Is(err, cause) {
					t.Fatal(err)
				}
			}
			for _, item := range terminal {
				if err := s.Renew(ctx, item.Job, time.Minute); err != nil {
					t.Fatal(err)
				}
			}
			if err := db.Table("advance_effects").Count(&count).Error; err != nil || count != 0 {
				t.Fatalf("receipts=%d err=%v", count, err)
			}
		})
	}
}
