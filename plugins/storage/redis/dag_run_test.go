package redis

import (
	"errors"
	"testing"
	"time"

	"github.com/liangyt123/stepharbor/src/dag"
	"github.com/liangyt123/stepharbor/src/dag/model"
	"github.com/liangyt123/stepharbor/src/queue"
)

func TestGraphLeaseRejectsConflictsAndCancels(t *testing.T) {
	graph, ctx := awaitTestGraph(t)
	base := graph.base
	const kind, run = "compute.~dag-run", "run"
	runner := graph.WithRunLease(kind, "1")
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	makeNode := func(id string, parents ...string) dag.NodeSpec {
		return dag.NodeSpec{ID: id, Parents: parents, Job: queue.Job{ID: model.JobID(run, id), Subject: run,
			Kind: "compute.start", Version: "1", ReadyAt: time.Now(), Payload: []byte{0, 255}}}
	}
	a, b := makeNode("a"), makeNode("b", "a")
	must(runner.Create(ctx, dag.GraphSpec{ID: run, MaxNodes: 2, MaxParallel: 1, Sealed: true}, []dag.NodeSpec{a, b}))
	n, err := base.Client.HLen(ctx, base.root()+":jobs").Result()
	must(err)
	if n != 1 {
		t.Fatalf("expected one graph lease, got %d jobs", n)
	}
	jobs, err := base.Claim(ctx, kind, "1", 1, time.Minute)
	must(err)
	if len(jobs) != 1 {
		t.Fatal(jobs)
	}
	lease := jobs[0]
	state, err := runner.LoadRun(ctx, lease)
	must(err)
	if state.Revision != 0 || state.MaxParallel != 1 || len(state.Nodes) != 2 || state.Nodes[1].Remaining != 1 ||
		len(state.Nodes[1].Parents) != 1 || state.Nodes[1].Parents[0] != 0 || string(state.Nodes[1].Job.Payload) != "\x00\xff" {
		t.Fatal(state)
	}
	completed := []dag.RunCheckpoint{
		{JobID: a.Job.ID, Status: dag.Succeeded, Result: []byte{1, 255}},
		{JobID: b.Job.ID, Status: dag.Pending, Remaining: 0},
	}
	must(runner.CheckpointRun(ctx, lease, 0, completed))
	last := []dag.RunCheckpoint{{JobID: b.Job.ID, Status: dag.Succeeded, Result: []byte{2, 255}}}
	if err := runner.CheckpointRun(ctx, lease, 0, last); !errors.Is(err, queue.ErrLeaseLost) {
		t.Fatalf("stale revision: %v", err)
	}
	outputs := base.root() + ":results"
	must(base.Client.HSet(ctx, outputs, b.Job.ID, "conflict").Err())
	if err := runner.CheckpointRun(ctx, lease, 1, last); err == nil {
		t.Fatal("checkpoint replaced a committed result")
	}
	must(base.Client.HDel(ctx, outputs, b.Job.ID).Err())
	state, err = runner.LoadRun(ctx, lease)
	must(err)
	if state.Revision != 1 || state.Nodes[0].Status != dag.Succeeded || string(state.Nodes[0].Result) != "\x01\xff" ||
		state.Nodes[1].Status != dag.Pending || state.Nodes[1].Remaining != 0 {
		t.Fatal(state)
	}
	must(runner.Cancel(ctx, run, "stop"))
	if err := runner.CheckpointRun(ctx, lease, 1, last); !errors.Is(err, queue.ErrLeaseLost) {
		t.Fatalf("cancelled lease: %v", err)
	}
	snapshot, err := runner.Snapshot(ctx, run)
	must(err)
	if !snapshot.Done() || snapshot.Nodes[0].Status != dag.Succeeded || snapshot.Nodes[1].Status != dag.Cancelled {
		t.Fatal(snapshot)
	}
}
