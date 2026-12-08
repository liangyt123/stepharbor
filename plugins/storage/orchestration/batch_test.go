package orchestration

import . "github.com/liangyt123/stepharbor/src/orchestration"

import (
	"context"
	"errors"
	"sort"
	"testing"
	"time"

	"github.com/liangyt123/stepharbor/internal/scenariotest"
	gormqueue "github.com/liangyt123/stepharbor/plugins/storage/gorm"
	"github.com/liangyt123/stepharbor/src/queue"
)

func TestSQLChildCompletionBatch(t *testing.T) {
	for _, backend := range []string{"sqlite", "postgres", "mysql"} {
		t.Run(backend, func(t *testing.T) {
			db := scenariotest.Open(t, backend, "batch_join_jobs", "batch_join_events", "batch_join_results", "batch_join_groups", "batch_join_children")
			base := gormqueue.Store{DB: db, Tables: queue.TableNames{Jobs: "batch_join_jobs", Events: "batch_join_events", Results: "batch_join_results"}}
			s, err := NewSQL(base, "batch_join")
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
			defer cancel()
			must := func(e error) {
				t.Helper()
				if e != nil {
					t.Fatal(e)
				}
			}
			must(s.EnsureTables(ctx))
			n := scenariotest.Size(40, 1000)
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
			g.Quorum = 3
			jobs := make([]queue.Job, n)
			for i := range jobs {
				jobs[i] = job(g.ChildID(i), "child")
			}
			must(base.Apply(ctx, p[0], queue.Transition{Wait: g.Wait(), Payload: []byte("0"), Effect: SpawnEffect(s, g, jobs)}))
			children := s.ChildStore()
			claimed, err := children.Claim(ctx, "child", "1", n, time.Minute)
			must(err)
			if len(claimed) != n {
				t.Fatal(len(claimed))
			}
			makeItem := func(j queue.Job) queue.ApplyItem {
				return queue.ApplyItem{Job: j, Transition: queue.Transition{Complete: true, Result: []byte(j.ID)}}
			}
			// Interleave a stale fence, then retry with the legitimate lease.
			stale := claimed[0]
			stale.Fence++
			valid := append([]queue.Job(nil), claimed[1:5]...)
			sort.Slice(valid, func(i, j int) bool { return valid[i].ID > valid[j].ID })
			// Reverse primary-key order intentionally: locking order must not
			// determine which three successful receipts satisfy the quorum.
			first := []queue.ApplyItem{makeItem(stale)}
			for _, j := range valid {
				first = append(first, makeItem(j))
			}
			result := children.ApplyBatch(ctx, first)
			if len(result) != 5 || !errors.Is(result[0], queue.ErrLeaseLost) {
				t.Fatalf("unexpected result %v", result)
			}
			for _, e := range result[1:] {
				must(e)
			}
			decision, err := s.Decision(ctx, g)
			must(err)
			if !decision.Satisfied || len(decision.Receipts) != 3 {
				t.Fatal(decision)
			}
			winners := map[string]bool{}
			for _, j := range valid[:3] {
				winners[j.ID] = true
			}
			for _, r := range decision.Receipts {
				if !winners[r.ID] {
					t.Fatal(r)
				}
			}
			// Duplicate valid ID is isolated; remaining receipts are immutable.
			result = children.ApplyBatch(ctx, []queue.ApplyItem{makeItem(claimed[0]), makeItem(claimed[0])})
			if len(result) != 2 || result[0] != nil || !errors.Is(result[1], queue.ErrLeaseLost) {
				t.Fatal(result)
			}
			start := time.Now()
			for i := 5; i < n; i += 32 {
				end := min(i+32, n)
				items := make([]queue.ApplyItem, 0, end-i)
				for _, j := range claimed[i:end] {
					items = append(items, makeItem(j))
				}
				for _, e := range children.ApplyBatch(ctx, items) {
					must(e)
				}
			}
			elapsed := time.Since(start)
			rows, err := s.Results(ctx, g)
			must(err)
			if len(rows) != n {
				t.Fatal(len(rows))
			}
			for i, r := range rows {
				if r.Failed || r.Index != i || r.ID != g.ChildID(i) || string(r.Payload) != r.ID {
					t.Fatal(r)
				}
			}
			after, err := s.Decision(ctx, g)
			must(err)
			if !after.Satisfied || len(after.Receipts) != 3 {
				t.Fatal(after)
			}
			for _, r := range after.Receipts {
				if !winners[r.ID] {
					t.Fatal(r)
				}
			}
			p, err = base.Claim(ctx, "parent", "1", 1, time.Minute)
			must(err)
			if len(p) != 1 {
				t.Fatal("parent not woken")
			}
			// Missing membership causes every acknowledged-looking write in the
			// shared transaction to roll back, including queue state and results.
			id2 := "rollback-parent"
			must(base.Transact(ctx, func(tx queue.Transaction) error { return base.Enqueue(ctx, tx, job(id2, id2)) }))
			p, err = base.Claim(ctx, id2, "1", 1, time.Minute)
			must(err)
			if len(p) != 1 {
				t.Fatal("missing rollback parent")
			}
			g2 := NewGroup(id2, 0, 0, time.Now().Add(time.Minute))
			must(base.Apply(ctx, p[0], queue.Transition{Wait: g2.Wait(), Payload: []byte("0"), Effect: SpawnEffect(s, g2, []queue.Job{job(g2.ChildID(0), "rollback-child"), job(g2.ChildID(1), "rollback-child")})}))
			cs, err := children.Claim(ctx, "rollback-child", "1", 2, time.Minute)
			must(err)
			if len(cs) != 2 {
				t.Fatal(len(cs))
			}
			// Delete only a test-owned receipt to force the aggregate effect to fail.
			if err := db.Table("batch_join_children").Where("id = ?", cs[1].ID).Delete(&childRow{}).Error; err != nil {
				t.Fatal(err)
			}
			result = children.ApplyBatch(ctx, []queue.ApplyItem{makeItem(cs[0]), makeItem(cs[1])})
			if len(result) != 2 || result[0] == nil || result[1] == nil {
				t.Fatal(result)
			}
			for _, j := range cs {
				must(children.Renew(ctx, j, time.Minute))
			}
			var group groupRow
			if err := db.Table("batch_join_groups").Where("id = ?", g2.ID).Take(&group).Error; err != nil || group.Finished != 0 {
				t.Fatal(group, err)
			}
			var count int64
			if err := db.Table("batch_join_results").Where("job_id IN ?", []string{cs[0].ID, cs[1].ID}).Count(&count).Error; err != nil || count != 0 {
				t.Fatal(count, err)
			}
			t.Logf("SCENARIO_REPORT scenario=child-complete-batch backend=%s children=%d measured=%d elapsed=%s completions_per_second=%.2f", backend, n, n-5, elapsed, float64(n-5)/elapsed.Seconds())
		})
	}
}
