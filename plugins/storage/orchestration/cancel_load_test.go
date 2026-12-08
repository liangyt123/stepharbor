package orchestration

import . "github.com/liangyt123/stepharbor/src/orchestration"

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/liangyt123/stepharbor/internal/scenariotest"
	gormqueue "github.com/liangyt123/stepharbor/plugins/storage/gorm"
	"github.com/liangyt123/stepharbor/src/queue"
)

func TestSQLScopeCancellationLoad(t *testing.T) {
	for _, backend := range []string{"sqlite", "postgres", "mysql"} {
		t.Run(backend, func(t *testing.T) {
			db := scenariotest.Open(t, backend, "bulk_cancel_jobs", "bulk_cancel_events", "bulk_cancel_results", "bulk_cancel_groups", "bulk_cancel_children")
			base := gormqueue.Store{DB: db, Tables: queue.TableNames{Jobs: "bulk_cancel_jobs", Events: "bulk_cancel_events", Results: "bulk_cancel_results"}}
			s, err := NewSQL(base, "bulk_cancel")
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
			defer cancel()
			must := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			must(s.EnsureTables(ctx))
			n := scenariotest.Size(100, 1000)
			id := "parent"
			job := func(id, kind string) queue.Job {
				return queue.Job{ID: id, Kind: kind, Version: "1", Subject: "test", Payload: []byte("0"), ReadyAt: time.Now()}
			}
			must(base.Transact(ctx, func(tx queue.Transaction) error { return base.Enqueue(ctx, tx, job(id, "parent")) }))
			p, err := base.Claim(ctx, "parent", "1", 1, time.Minute)
			must(err)
			if len(p) != 1 {
				t.Fatal("missing parent")
			}
			g := NewGroup(id, 0, 0, time.Now().Add(time.Minute))
			g.Policy = WaitQuorum
			g.Quorum = n - 10
			jobs := make([]queue.Job, n)
			for i := range jobs {
				jobs[i] = job(g.ChildID(i), "child")
			}
			start := time.Now()
			must(base.Apply(ctx, p[0], queue.Transition{Wait: g.Wait(), Payload: []byte("0"), Effect: SpawnEffect(s, g, jobs)}))
			spawnTime := time.Since(start)
			child := s.ChildStore()
			claimed, err := child.Claim(ctx, "child", "1", 2, time.Minute)
			must(err)
			if len(claimed) != 2 {
				t.Fatal("missing children")
			}
			must(child.Apply(ctx, claimed[0], queue.Transition{Complete: true, Result: []byte("ok")}))
			start = time.Now()
			count, err := s.Cancel(ctx, g, "budget exhausted")
			must(err)
			elapsed := time.Since(start)
			if count != n-1 {
				t.Fatalf("cancelled=%d expected=%d", count, n-1)
			}
			decision, err := s.Decision(ctx, g)
			must(err)
			// Quorum becomes impossible at the eleventh cancellation, with
			// one prior success: 12 receipts total, independent of group size.
			if decision.Satisfied || len(decision.Receipts) != 12 {
				t.Fatalf("bad decision %+v", decision)
			}
			rows, err := s.Results(ctx, g)
			must(err)
			if len(rows) != n {
				t.Fatal(len(rows))
			}
			for i, r := range rows {
				if r.ID != g.ChildID(i) || r.Index != i {
					t.Fatal(fmt.Sprintf("bad index %d", i))
				}
			}
			count, err = s.Cancel(ctx, g, "duplicate")
			must(err)
			if count != 0 {
				t.Fatal(count)
			}
			p, err = base.Claim(ctx, "parent", "1", 1, time.Minute)
			must(err)
			if len(p) != 1 {
				t.Fatal("parent not woken")
			}
			t.Logf("SCENARIO_REPORT scenario=scope-cancel backend=%s children=%d spawn_ms=%.3f cancel_ms=%.3f cancelled_per_second=%.2f", backend, n, float64(spawnTime.Microseconds())/1000, float64(elapsed.Microseconds())/1000, float64(n-1)/elapsed.Seconds())
		})
	}
}
