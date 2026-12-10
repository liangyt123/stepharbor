package memory

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/liangyt123/stepharbor/src/dag"
	"github.com/liangyt123/stepharbor/src/orchestration"
	"github.com/liangyt123/stepharbor/src/queue"
)

func TestJoinLeaseStoresOneJobAndFencesTakeover(t *testing.T) {
	ctx := context.Background()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	base, err := New()
	must(err)
	join := base.Joins()
	const route = "compute.~join-run"
	leased := join.WithBatchLease(route, "1")
	worker := join.ChildStore()
	readyAt := time.Now()
	job := func(id, kind string) queue.Job {
		return queue.Job{ID: id, Subject: id, Kind: kind, Version: "1", ReadyAt: readyAt, Payload: []byte("input")}
	}
	claim := func(kind string) queue.Job {
		t.Helper()
		jobs, err := worker.Claim(ctx, kind, "1", 2, time.Minute)
		must(err)
		if len(jobs) != 1 {
			t.Fatalf("claim %q: %+v", kind, jobs)
		}
		return jobs[0]
	}
	must(base.Transact(ctx, func(tx queue.Transaction) error { return base.Enqueue(ctx, tx, job("parent", "parent")) }))
	parent := claim("parent")
	group := orchestration.NewGroup(parent.ID, parent.Generation, parent.ReplayCount, time.Now().Add(time.Minute))
	a, b, c := group.ChildID(0), group.ChildID(1), group.ChildID(2)
	children := []queue.Job{job(a, "compute.start"), job(b, "compute.start"), job(c, "compute.start")}
	plan := leased.SpawnTransition(group, children)
	must(base.Apply(ctx, parent, queue.Transition{Wait: group.Wait(), Effect: plan.Effect, KeepPayload: true}))
	must(base.Transact(ctx, func(raw queue.Transaction) error {
		tx := raw.(*transaction)
		it, err := tx.inner.Get("jobs", "id")
		if err != nil {
			return err
		}
		count := 0
		for v := it.Next(); v != nil; v = it.Next() {
			count++
		}
		if count != 2 {
			t.Fatalf("expected only parent and batch queue jobs, got %d", count)
		}
		return nil
	}))
	if err := base.Transact(ctx, func(tx queue.Transaction) error { return base.Enqueue(ctx, tx, children[0]) }); err == nil {
		t.Fatal("an ordinary queue job overwrote a leased member identity")
	}
	children[1].Payload[0] = 'x'
	owner := claim(route)
	first := dag.RunCheckpoint{JobID: a, Status: dag.Succeeded, Attempts: 1, Result: []byte("a")}
	pending := dag.RunCheckpoint{JobID: b, Status: dag.Pending, Attempts: 1, RetryAt: time.Now().Add(time.Second)}
	if err := leased.CheckpointRun(ctx, owner, 0, []dag.RunCheckpoint{first, first}); err == nil {
		t.Fatal("duplicate result was accepted")
	}
	must(leased.CheckpointRun(ctx, owner, 0, []dag.RunCheckpoint{first, pending}))
	first.Result[0] = 'x'
	if _, err := join.Results(ctx, group); !errors.Is(err, orchestration.ErrPending) {
		t.Fatalf("partial checkpoint completed the join: %v", err)
	}
	must(base.Transact(ctx, func(raw queue.Transaction) error {
		tx := raw.(*transaction)
		holder, err := get(tx.inner, owner.ID)
		if err != nil {
			return err
		}
		holder.LeaseUntil = time.Now().Add(-time.Second)
		return put(tx, &holder)
	}))
	takeover := claim(route)
	state, err := leased.LoadRun(ctx, takeover)
	must(err)
	if state.Revision != 1 || len(state.Nodes) != 2 || state.Nodes[0].ID != b || state.Nodes[1].ID != c ||
		state.Nodes[0].Attempts != 1 || !state.Nodes[0].RetryAt.Equal(pending.RetryAt) || string(state.Nodes[0].Job.Payload) != "input" {
		t.Fatal(state)
	}
	last := []dag.RunCheckpoint{{JobID: b, Status: dag.Succeeded, Attempts: 2, Result: []byte("b")}}
	if err := leased.CheckpointRun(ctx, owner, 1, last); !errors.Is(err, queue.ErrLeaseLost) {
		t.Fatalf("expired lease: %v", err)
	}
	if err := leased.CheckpointRun(ctx, takeover, 0, last); !errors.Is(err, queue.ErrLeaseLost) {
		t.Fatalf("stale revision: %v", err)
	}
	if err := worker.Apply(ctx, takeover, queue.Transition{Complete: true}); err == nil {
		t.Fatal("incomplete batch lease was acknowledged")
	}
	changed, err := join.Cancel(ctx, group, "stop")
	must(err)
	if changed != 2 {
		t.Fatalf("cancelled %d members", changed)
	}
	if err := leased.CheckpointRun(ctx, takeover, 1, last); !errors.Is(err, queue.ErrLeaseLost) {
		t.Fatalf("cancelled lease: %v", err)
	}
	results, err := join.Results(ctx, group)
	must(err)
	if len(results) != 3 || string(results[0].Payload) != "a" || !results[1].Cancelled || !results[2].Cancelled {
		t.Fatal(results)
	}
	page, err := join.ReceiptsAfter(ctx, group, 1)
	must(err)
	if !page.Finished || page.Cursor != 3 || len(page.Receipts) != 2 || page.Receipts[0].ID != b || page.Receipts[1].ID != c {
		t.Fatal(page)
	}
	if parent = claim("parent"); parent.WaitKey != group.Key() {
		t.Fatal(parent)
	}
	must(base.Apply(ctx, parent, queue.Transition{Complete: true}))
	released, err := join.ReleaseGroup(ctx, group)
	must(err)
	if !released {
		t.Fatal("terminal group was not released")
	}
}
