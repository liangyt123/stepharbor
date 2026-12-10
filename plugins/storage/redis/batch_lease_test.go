package redis

import (
	"errors"
	"testing"
	"time"

	"github.com/liangyt123/stepharbor/src/dag"
	"github.com/liangyt123/stepharbor/src/orchestration"
	"github.com/liangyt123/stepharbor/src/queue"
)

func TestBatchLeaseTakeoverAndCancel(t *testing.T) {
	graph, ctx := awaitTestGraph(t)
	base := graph.base
	join := JoinStore{Base: base}
	const route = "compute.~join-run"
	batch := join.WithBatchLease(route, "1")
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	job := func(id, kind string) queue.Job {
		return queue.Job{ID: id, Kind: kind, Version: "1", Subject: "request", ReadyAt: time.Now(), Payload: []byte{0, 255}}
	}
	claim := func(kind string, lease time.Duration) queue.Job {
		t.Helper()
		items, err := base.Claim(ctx, kind, "1", 2, lease)
		must(err)
		if len(items) != 1 {
			t.Fatalf("claim %s: %+v", kind, items)
		}
		return items[0]
	}
	must(base.Transact(ctx, func(tx queue.Transaction) error { return base.Enqueue(ctx, tx, job("parent", "parent")) }))
	parent := claim("parent", time.Minute)
	group := orchestration.NewGroup(parent.ID, parent.Generation, parent.ReplayCount, time.Now().Add(time.Minute))
	a, b := group.ChildID(0), group.ChildID(1)
	spawn := batch.SpawnTransition(group, []queue.Job{job(a, "compute.run"), job(b, "compute.run")})
	must(base.Apply(ctx, parent, queue.Transition{Wait: group.Wait(), Spawn: spawn.Transition, KeepPayload: true}))
	if items, err := base.Claim(ctx, "compute.run", "1", 2, time.Minute); err != nil || len(items) != 0 {
		t.Fatalf("batch members entered the ordinary queue: %+v %v", items, err)
	}
	first := claim(route, 300*time.Millisecond)
	state, err := batch.LoadRun(ctx, first)
	must(err)
	if state.Revision != 0 || len(state.Nodes) != 2 || state.Nodes[0].Job.ID != a || string(state.Nodes[0].Job.Payload) != "\x00\xff" {
		t.Fatal(state)
	}
	finish := func(id, result string) dag.RunCheckpoint {
		return dag.RunCheckpoint{JobID: id, Status: dag.Succeeded, Attempts: 1, Result: []byte(result)}
	}
	retryAt := time.Now().Add(time.Second).Truncate(time.Millisecond)
	must(batch.CheckpointRun(ctx, first, 0, []dag.RunCheckpoint{finish(a, "\x01\xff"),
		{JobID: b, Status: dag.Pending, Attempts: 1, RetryAt: retryAt}}))
	if _, err := join.Results(ctx, group); !errors.Is(err, orchestration.ErrPending) {
		t.Fatalf("partial checkpoint released join: %v", err)
	}
	var second queue.Job
	for second.ID == "" {
		items, err := base.Claim(ctx, route, "1", 1, time.Minute)
		must(err)
		if len(items) == 1 {
			second = items[0]
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal("expired batch lease was not reclaimed")
		case <-time.After(5 * time.Millisecond):
		}
	}
	state, err = batch.LoadRun(ctx, second)
	must(err)
	if state.Revision != 1 || len(state.Nodes) != 1 || state.Nodes[0].Job.ID != b ||
		state.Nodes[0].Attempts != 1 || !state.Nodes[0].RetryAt.Equal(retryAt) {
		t.Fatal(state)
	}
	last := finish(b, "last")
	last.Attempts = 2
	for _, stale := range []struct {
		job queue.Job
		rev int64
	}{{first, 1}, {second, 0}} {
		if err := batch.CheckpointRun(ctx, stale.job, stale.rev, []dag.RunCheckpoint{last}); !errors.Is(err, queue.ErrLeaseLost) {
			t.Fatalf("stale checkpoint: %v", err)
		}
	}
	eventKey := base.root() + ":events:" + parent.ID
	must(base.Transact(ctx, func(tx queue.Transaction) error {
		return base.EmitEvent(ctx, tx, parent.ID, group.Key(), []byte("conflicting event"))
	}))
	if err := batch.CheckpointRun(ctx, second, 1, []dag.RunCheckpoint{last}); !errors.Is(err, ErrEventConflict) {
		t.Fatalf("conflicting wake committed: %v", err)
	}
	must(base.Client.HDel(ctx, eventKey, group.Key()).Err())
	state, err = batch.LoadRun(ctx, second)
	must(err)
	if state.Revision != 1 || len(state.Nodes) != 1 || state.Nodes[0].ID != b {
		t.Fatalf("partial write after event conflict: %+v", state)
	}
	n, err := join.Cancel(ctx, group, "stop")
	must(err)
	if n != 1 {
		t.Fatalf("cancelled %d children", n)
	}
	n, err = join.Cancel(ctx, group, "stop")
	must(err)
	if n != 0 {
		t.Fatalf("repeated cancel changed %d children", n)
	}
	if err := batch.CheckpointRun(ctx, second, 1, []dag.RunCheckpoint{last}); !errors.Is(err, queue.ErrLeaseLost) {
		t.Fatalf("cancelled checkpoint: %v", err)
	}
	results, err := join.Results(ctx, group)
	must(err)
	if len(results) != 2 || string(results[0].Payload) != "\x01\xff" || !results[1].Cancelled || results[1].Error != "stop" {
		t.Fatal(results)
	}
	parent = claim("parent", time.Minute)
	if parent.WaitKey != group.Key() {
		t.Fatalf("parent lost the original wait: %+v", parent)
	}
	must(base.Apply(ctx, parent, queue.Transition{Complete: true}))
	released, err := join.ReleaseGroup(ctx, group)
	must(err)
	if !released {
		t.Fatal("cancelled batch receipts were not released")
	}
}
