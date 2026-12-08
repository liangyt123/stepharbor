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

func TestGroupedEffectOneBulkCallAndRollback(t *testing.T) {
	for _, backend := range []string{"sqlite", "postgres", "mysql"} {
		t.Run(backend, func(t *testing.T) {
			db := scenariotest.Open(t, backend, "group_jobs", "group_events", "group_results", "group_receipts")
			s := Store{DB: db, Tables: queue.TableNames{Jobs: "group_jobs", Events: "group_events", Results: "group_results"}}
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			if err := s.EnsureTables(ctx); err != nil {
				t.Fatal(err)
			}
			type receipt struct {
				ID string `gorm:"primaryKey;size:128"`
			}
			if err := db.Table("group_receipts").AutoMigrate(&receipt{}); err != nil {
				t.Fatal(err)
			}
			calls := 0
			var sizes []int
			fail := false
			cause := errors.New("bulk effect failure")
			group := queue.NewEffectGroup(func(tx queue.Transaction, rows []receipt) error {
				calls++
				sizes = append(sizes, len(rows))
				if err := tx.(*gorm.DB).Table("group_receipts").Create(&rows).Error; err != nil {
					return err
				}
				if fail {
					return cause
				}
				return nil
			})
			for _, id := range []string{"a", "b", "c", "d"} {
				if err := s.Transact(ctx, func(tx queue.Transaction) error {
					return s.Enqueue(ctx, tx, queue.Job{ID: id, Kind: "start", Version: "1", Subject: "test", Payload: []byte("x"), ReadyAt: time.Now()})
				}); err != nil {
					t.Fatal(err)
				}
			}
			jobs, err := s.Claim(ctx, "start", "1", 4, time.Minute)
			if err != nil || len(jobs) != 4 {
				t.Fatalf("jobs=%d err=%v", len(jobs), err)
			}
			items := make([]queue.ApplyItem, 4)
			for i, j := range jobs {
				e := group(receipt{ID: j.ID})
				items[i] = queue.ApplyItem{Job: j, Transition: queue.Transition{Complete: true, Effect: e.Apply, BatchEffect: true, GroupedEffect: e}}
			}
			fail = true
			for _, err := range s.ApplyBatch(ctx, items[:2]) {
				if !errors.Is(err, cause) {
					t.Fatal(err)
				}
			}
			var count int64
			if err := db.Table("group_receipts").Count(&count).Error; err != nil || count != 0 {
				t.Fatalf("rollback count=%d err=%v", count, err)
			}
			fail = false
			stale := items[2].Job
			items[2].Job.Fence++
			errs := s.ApplyBatch(ctx, items)
			for i, err := range errs {
				if i == 2 {
					if !errors.Is(err, queue.ErrLeaseLost) {
						t.Fatal(err)
					}
				} else if err != nil {
					t.Fatal(err)
				}
			}
			if calls != 2 || sizes[0] != 2 || sizes[1] != 3 {
				t.Fatalf("group sizes %v", sizes)
			}
			if err := db.Table("group_receipts").Count(&count).Error; err != nil || count != 3 {
				t.Fatalf("count=%d err=%v", count, err)
			}
			if err := s.Apply(ctx, stale, items[2].Transition); err != nil {
				t.Fatal(err)
			}
			if calls != 3 || sizes[2] != 1 {
				t.Fatalf("fallback sizes %v", sizes)
			}
		})
	}
}
