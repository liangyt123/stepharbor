package orchestration

import . "github.com/liangyt123/stepharbor/src/orchestration"

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/liangyt123/stepharbor/internal/scenariotest"
	gormqueue "github.com/liangyt123/stepharbor/plugins/storage/gorm"
	"github.com/liangyt123/stepharbor/src/queue"
)

func TestSQLChildContinuation(t *testing.T) {
	for _, backend := range []string{"sqlite", "postgres", "mysql"} {
		t.Run(backend, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
			defer cancel()
			db := scenariotest.Open(t, backend, "child_next_jobs", "child_next_events", "child_next_results", "child_next_groups", "child_next_children")
			base := gormqueue.Store{DB: db, Tables: queue.TableNames{Jobs: "child_next_jobs", Events: "child_next_events", Results: "child_next_results"}, Wakeup: &queue.Wakeup{}}
			store, err := NewSQL(base, "child_next")
			if err != nil {
				t.Fatal(err)
			}
			must := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			must(store.EnsureTables(ctx))
			child := store.ChildStore()
			if !child.SupportsContinuation() {
				t.Fatal("missing continuation")
			}
			job := func(id, kind string) queue.Job {
				return queue.Job{ID: id, Kind: kind, Version: "1", Subject: "test", ReadyAt: time.Now(), Payload: []byte("0")}
			}
			must(base.Transact(ctx, func(tx queue.Transaction) error { return base.Enqueue(ctx, tx, job("parent", "parent")) }))
			p, err := base.Claim(ctx, "parent", "1", 1, time.Minute)
			must(err)
			if len(p) != 1 {
				t.Fatal(len(p))
			}
			group := NewGroup("parent", 0, 0, time.Now().Add(time.Minute))
			ready := child.ReadySignal()
			must(base.Apply(ctx, p[0], queue.Transition{Wait: group.Wait(), KeepPayload: true, Effect: SpawnEffect(store, group, []queue.Job{job(group.ChildID(0), "child.a"), job(group.ChildID(1), "child.a")})}))
			select {
			case <-ready:
			default:
				t.Fatal("missing ready notification")
			}
			exists, err := child.HasReady(ctx, "child.a", "1")
			must(err)
			if !exists {
				t.Fatal("missing ready child")
			}
			jobs, err := child.Claim(ctx, "child.a", "1", 2, time.Minute)
			must(err)
			if len(jobs) != 2 {
				t.Fatal(len(jobs))
			}
			if _, err := child.Advance(ctx, jobs[0], queue.Transition{Complete: true}, time.Minute); err == nil {
				t.Fatal("continuation accepted terminal change")
			}
			invalid := child.AdvanceBatch(ctx, []queue.ApplyItem{{Job: jobs[0], Transition: queue.Transition{Complete: true}}}, time.Minute)
			if len(invalid) != 1 || invalid[0].Err == nil {
				t.Fatal(invalid)
			}
			next, err := child.Advance(ctx, jobs[0], queue.Transition{Next: "child.b", KeepPayload: true}, time.Minute)
			must(err)
			if next.Fence != jobs[0].Fence+2 || next.Generation != jobs[0].Generation+1 {
				t.Fatal(next)
			}
			// The original fence is no longer valid.
			if err := child.Apply(ctx, jobs[0], queue.Transition{Complete: true}); !errors.Is(err, queue.ErrLeaseLost) {
				t.Fatal(err)
			}
			batch := child.AdvanceBatch(ctx, []queue.ApplyItem{{Job: next, Transition: queue.Transition{Next: "child.c", KeepPayload: true}}, {Job: jobs[1], Transition: queue.Transition{Next: "child.c", KeepPayload: true}}}, time.Minute)
			if len(batch) != 2 {
				t.Fatal(batch)
			}
			for _, r := range batch {
				must(r.Err)
				if r.Job.Kind != "child.c" {
					t.Fatal(r.Job)
				}
			}
			if _, err := store.Results(ctx, group); !errors.Is(err, ErrPending) {
				t.Fatal("premature join", err)
			}
			if _, err := store.Decision(ctx, group); !errors.Is(err, ErrPending) {
				t.Fatal("premature decision", err)
			}
			signal, release := child.SubscribeResult(batch[0].Job.ID)
			defer release()
			for _, err := range child.ApplyBatch(ctx, []queue.ApplyItem{{Job: batch[0].Job, Transition: queue.Transition{Complete: true, Result: []byte("7")}}, {Job: batch[1].Job, Transition: queue.Transition{Complete: true, Result: []byte("9")}}}) {
				must(err)
			}
			select {
			case <-signal:
			default:
				t.Fatal("missing result notification")
			}
			rows, err := store.Results(ctx, group)
			must(err)
			if len(rows) != 2 {
				t.Fatal(rows)
			}
			if !errors.Is(child.ReplayFailed(ctx, "child.c", "1", batch[0].Job.ID, time.Now()), ErrChildReplay) {
				t.Fatal("child replay allowed")
			}
			p, err = base.Claim(ctx, "parent", "1", 1, time.Minute)
			must(err)
			if len(p) != 1 {
				t.Fatal("parent not woken")
			}
		})
	}
}
