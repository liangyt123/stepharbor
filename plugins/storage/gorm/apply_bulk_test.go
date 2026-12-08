package gorm

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/liangyt123/stepharbor/internal/scenariotest"
	recordcodec "github.com/liangyt123/stepharbor/plugins/codec/record"
	"github.com/liangyt123/stepharbor/src/queue"
)

func TestPortableBulkApply(t *testing.T) {
	for _, backend := range []string{"sqlite", "postgres", "mysql"} {
		t.Run(backend, func(t *testing.T) {
			db := scenariotest.Open(t, backend, "bulk_jobs", "bulk_events", "bulk_results")
			s := Store{DB: db, Tables: queue.TableNames{Jobs: "bulk_jobs", Events: "bulk_events", Results: "bulk_results"}}
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			if err := s.EnsureTables(ctx); err != nil {
				t.Fatal(err)
			}
			initial := []byte{0, 255, 128, 7}
			jobs := make([]queue.Job, 8)
			for i := range jobs {
				jobs[i] = queue.Job{ID: fmt.Sprintf("j%d", i), Kind: "start", Version: "1", Subject: "test", Payload: initial, ReadyAt: time.Now()}
			}
			if err := s.Transact(ctx, func(tx queue.Transaction) error { return s.EnqueueBatch(ctx, tx, jobs) }); err != nil {
				t.Fatal(err)
			}
			claimed, err := s.Claim(ctx, "start", "1", 8, time.Minute)
			if err != nil || len(claimed) != 8 {
				t.Fatalf("claim=%d err=%v", len(claimed), err)
			}
			items := make([]queue.ApplyItem, 8)
			for i, j := range claimed {
				out := queue.Transition{Next: fmt.Sprintf("next%d", i), Payload: []byte{byte(i), 0, 255, 128}}
				if i < 2 {
					out = queue.Transition{Complete: true, Result: []byte(`"ok"`)}
				}
				if i >= 2 && i < 4 {
					out.KeepPayload = true
					out.Payload = j.Payload
				}
				items[i] = queue.ApplyItem{Job: j, Transition: out}
			}
			// All three bulk shapes execute in one committed transaction.
			for _, err := range s.ApplyBatch(ctx, items) {
				if err != nil {
					t.Fatal(err)
				}
			}
			for i := 0; i < 2; i++ {
				var result string
				if err := s.LoadResult(ctx, claimed[i].ID, &result, recordcodec.UnmarshalRecord); err != nil || result != "ok" {
					t.Fatalf("result=%s err=%v", result, err)
				}
			}
			var next []queue.Job
			for i := 2; i < 8; i++ {
				leased, err := s.Claim(ctx, fmt.Sprintf("next%d", i), "1", 1, time.Minute)
				if err != nil || len(leased) != 1 {
					t.Fatalf("next=%v err=%v", leased, err)
				}
				j := leased[0]
				if !bytes.Equal(j.Payload, items[i].Transition.Payload) || j.Generation != 1 || j.Fence != 3 || j.Attempt != 1 {
					t.Fatalf("unexpected next metadata/payload: %+v", j)
				}
				next = append(next, j)
			}
			// Partial bulk update must roll back before per-fence fallback.
			stale := next[1]
			stale.Fence++
			terminal := queue.Transition{Complete: true, Result: []byte(`"done"`)}
			errs := s.ApplyBatch(ctx, []queue.ApplyItem{{Job: next[0], Transition: terminal}, {Job: stale, Transition: terminal}, {Job: next[2], Transition: terminal}})
			if len(errs) != 3 || errs[0] != nil || !errors.Is(errs[1], queue.ErrLeaseLost) || errs[2] != nil {
				t.Fatal(errs)
			}
			if err := s.Renew(ctx, next[1], time.Minute); err != nil {
				t.Fatal(err)
			}
			for _, i := range []int{0, 2} {
				var result string
				if err := s.LoadResult(ctx, next[i].ID, &result, recordcodec.UnmarshalRecord); err != nil || result != "done" {
					t.Fatalf("fallback result=%s err=%v", result, err)
				}
			}
			// Expired fence is rejected even if every identity is otherwise valid.
			if err := db.Table(s.Tables.Jobs).Where("id = ?", next[4].ID).Update("lease_until", time.Now().UTC().Add(-time.Second)).Error; err != nil {
				t.Fatal(err)
			}
			errs = s.ApplyBatch(ctx, []queue.ApplyItem{{Job: next[3], Transition: terminal}, {Job: next[4], Transition: terminal}})
			if len(errs) != 2 || errs[0] != nil || !errors.Is(errs[1], queue.ErrLeaseLost) {
				t.Fatal(errs)
			}
		})
	}
}
