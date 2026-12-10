package memory

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/liangyt123/stepharbor/src/dag"
	"github.com/liangyt123/stepharbor/src/queue"
)

func TestGraphLeaseCheckpointTakeoverAndCancel(t *testing.T) {
	ctx := context.Background()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	base, err := New()
	must(err)
	const runID, route = "leased", "graph.~dag-run"
	graph := base.Graphs().WithRunLease(route, "1")
	a, b := graphSpecNode(runID, "a"), graphSpecNode(runID, "b", "a")
	b.Job.Payload = []byte("b input")
	must(graph.Create(ctx, dag.GraphSpec{ID: runID, MaxNodes: 2, MaxParallel: 1, Sealed: true}, []dag.NodeSpec{a, b}))
	worker := graph.WorkerStore()
	if jobs, err := worker.Claim(ctx, "graph.run", "1", 2, time.Minute); err != nil || len(jobs) != 0 {
		t.Fatalf("leased nodes entered the queue: %+v %v", jobs, err)
	}
	claim := func() queue.Job {
		t.Helper()
		jobs, err := worker.Claim(ctx, route, "1", 1, time.Minute)
		must(err)
		if len(jobs) != 1 {
			t.Fatal(jobs)
		}
		return jobs[0]
	}
	first := claim()
	state, err := graph.LoadRun(ctx, first)
	must(err)
	if state.Revision != 0 || len(state.Nodes) != 2 || state.Nodes[1].Remaining != 1 ||
		len(state.Nodes[1].Parents) != 1 || state.Nodes[1].Parents[0] != 0 {
		t.Fatal(state)
	}
	state.Nodes[1].Job.Payload[0] = 'x'
	readyAt := time.Now().Add(time.Second)
	root := dag.RunCheckpoint{JobID: a.Job.ID, Status: dag.Succeeded, Result: []byte("root")}
	next := dag.RunCheckpoint{JobID: b.Job.ID, Status: dag.Pending, Attempts: 1, RetryAt: readyAt}
	if err := graph.CheckpointRun(ctx, first, 0, []dag.RunCheckpoint{root, {JobID: "absent", Status: dag.Pending}}); !errors.Is(err, queue.ErrLeaseLost) {
		t.Fatalf("invalid checkpoint: %v", err)
	}
	must(graph.CheckpointRun(ctx, first, 0, []dag.RunCheckpoint{root, next}))
	root.Result[0] = 'x'
	must(base.Transact(ctx, func(raw queue.Transaction) error {
		tx := raw.(*transaction)
		r, err := get(tx.inner, first.ID)
		if err != nil {
			return err
		}
		r.LeaseUntil = time.Now().Add(-time.Second)
		return put(tx, &r)
	}))
	second := claim()
	state, err = graph.LoadRun(ctx, second)
	must(err)
	if state.Revision != 1 || string(state.Nodes[0].Result) != "root" || string(state.Nodes[1].Job.Payload) != "b input" ||
		state.Nodes[1].Remaining != 0 || state.Nodes[1].Attempts != 1 || !state.Nodes[1].RetryAt.Equal(readyAt) {
		t.Fatal(state)
	}
	done := []dag.RunCheckpoint{{JobID: b.Job.ID, Status: dag.Succeeded, Result: []byte("child")}}
	if err := graph.CheckpointRun(ctx, first, 1, done); !errors.Is(err, queue.ErrLeaseLost) {
		t.Fatalf("expired lease: %v", err)
	}
	if err := graph.CheckpointRun(ctx, second, 0, done); !errors.Is(err, queue.ErrLeaseLost) {
		t.Fatalf("stale revision: %v", err)
	}
	if err := worker.Apply(ctx, second, queue.Transition{Complete: true}); err == nil {
		t.Fatal("incomplete graph lease was acknowledged")
	}
	must(graph.Cancel(ctx, runID, "stop"))
	if err := graph.CheckpointRun(ctx, second, 1, done); !errors.Is(err, queue.ErrLeaseLost) {
		t.Fatalf("cancelled lease: %v", err)
	}
	snapshot, err := graph.Snapshot(ctx, runID)
	must(err)
	if !snapshot.Done() || snapshot.Nodes[0].Status != dag.Succeeded || snapshot.Nodes[1].Status != dag.Cancelled {
		t.Fatal(snapshot)
	}
	must(graph.(*GraphStore).LoadGraphResults(ctx, []string{a.Job.ID}, func(_ int, value []byte) error {
		if string(value) != "root" {
			t.Fatal(string(value))
		}
		return nil
	}))
}
