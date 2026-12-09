package memory

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/liangyt123/stepharbor/src/dag/model"
	"github.com/liangyt123/stepharbor/src/queue"
)

func graphSpecNode(run, id string, parents ...string) model.NodeSpec {
	return model.NodeSpec{ID: id, Parents: parents, Job: queue.Job{
		ID: model.JobID(run, id), Kind: "graph.run", Version: "1", Subject: run, ReadyAt: time.Now(),
	}}
}

func TestGraphTerminalAccounting(t *testing.T) {
	ctx := context.Background()
	base, err := New()
	if err != nil {
		t.Fatal(err)
	}
	graph := base.Graphs()
	worker := graph.WorkerStore()
	spec := model.GraphSpec{ID: "run", MaxNodes: 4, MaxParallel: 1}
	if err := graph.Create(ctx, spec, []model.NodeSpec{
		graphSpecNode("run", "a"),
		graphSpecNode("run", "b", "a"),
		graphSpecNode("run", "c", "b"),
	}); err != nil {
		t.Fatal(err)
	}
	claim := func(id string) queue.Job {
		t.Helper()
		jobs, err := worker.Claim(ctx, "graph.run", "1", 2, time.Minute)
		if err != nil || len(jobs) != 1 || jobs[0].ID != model.JobID("run", id) {
			t.Fatal(jobs, err)
		}
		return jobs[0]
	}
	a := claim("a")
	rollback := errors.New("rollback")
	if err := worker.Apply(ctx, a, queue.Transition{Complete: true, Effect: func(queue.Transaction) error {
		return rollback
	}}); !errors.Is(err, rollback) {
		t.Fatal(err)
	}
	snap, err := graph.Snapshot(ctx, "run")
	if err != nil || snap.Terminal != 0 || snap.InFlight != 1 || snap.Nodes[1].Status != model.Pending {
		t.Fatal(snap, err)
	}
	if err := worker.Apply(ctx, a, queue.Transition{Complete: true}); err != nil {
		t.Fatal(err)
	}
	if err := worker.Apply(ctx, a, queue.Transition{Complete: true}); !errors.Is(err, queue.ErrLeaseLost) {
		t.Fatal(err)
	}
	b := claim("b")
	if err := worker.Fail(ctx, b, errors.New("failed")); err != nil {
		t.Fatal(err)
	}
	if err := graph.Append(ctx, "run", []model.NodeSpec{graphSpecNode("run", "d", "c")}); err != nil {
		t.Fatal(err)
	}
	if err := graph.Seal(ctx, "run"); err != nil {
		t.Fatal(err)
	}
	snap, err = graph.Snapshot(ctx, "run")
	if err != nil || !snap.Done() || snap.InFlight != 0 || snap.Terminal != 4 {
		t.Fatal(snap, err)
	}
	want := []model.Status{model.Succeeded, model.Failed, model.Blocked, model.Blocked}
	for i, status := range want {
		if snap.Nodes[i].Status != status {
			t.Fatal(snap.Nodes)
		}
	}
}

func TestGraphCancellationFencesWorker(t *testing.T) {
	ctx := context.Background()
	base, err := New()
	if err != nil {
		t.Fatal(err)
	}
	graph := base.Graphs()
	spec := model.GraphSpec{ID: "cancel", MaxNodes: 2, MaxParallel: 1}
	if err := graph.Create(ctx, spec, []model.NodeSpec{
		graphSpecNode("cancel", "a"),
		graphSpecNode("cancel", "b", "a"),
	}); err != nil {
		t.Fatal(err)
	}
	worker := graph.WorkerStore()
	jobs, err := worker.Claim(ctx, "graph.run", "1", 1, time.Minute)
	if err != nil || len(jobs) != 1 {
		t.Fatal(jobs, err)
	}
	if err := graph.Cancel(ctx, "cancel", "stop"); err != nil {
		t.Fatal(err)
	}
	if err := worker.Apply(ctx, jobs[0], queue.Transition{Complete: true}); !errors.Is(err, queue.ErrLeaseLost) {
		t.Fatal(err)
	}
	snap, err := graph.Snapshot(ctx, "cancel")
	if err != nil || !snap.Done() || snap.InFlight != 0 || snap.Nodes[0].Status != model.Cancelled || snap.Nodes[1].Status != model.Cancelled {
		t.Fatal(snap, err)
	}
}

func TestGraphAdmitsReadyNodesInPositionOrder(t *testing.T) {
	ctx := context.Background()
	base, err := New()
	if err != nil {
		t.Fatal(err)
	}
	graph := base.Graphs()
	worker := graph.WorkerStore()
	for _, run := range []string{"run-other", "run"} {
		spec := model.GraphSpec{ID: run, MaxNodes: 3, MaxParallel: 1}
		if err := graph.Create(ctx, spec, []model.NodeSpec{
			graphSpecNode(run, "root"),
			graphSpecNode(run, "z-child", "root"),
		}); err != nil {
			t.Fatal(err)
		}
		if err := graph.Append(ctx, run, []model.NodeSpec{graphSpecNode(run, "a-child")}); err != nil {
			t.Fatal(err)
		}
	}

	// After the root completes, the newly ready child precedes the
	// already-ready appended node because it has the earlier position.
	jobs, err := worker.Claim(ctx, "graph.run", "1", 2, time.Minute)
	if err != nil || len(jobs) != 2 {
		t.Fatal(jobs, err)
	}
	for _, job := range jobs {
		if job.ID == model.JobID("run", "root") {
			if err := worker.Apply(ctx, job, queue.Transition{Complete: true}); err != nil {
				t.Fatal(err)
			}
		}
	}
	next, err := worker.Claim(ctx, "graph.run", "1", 2, time.Minute)
	if err != nil || len(next) != 1 || next[0].ID != model.JobID("run", "z-child") {
		t.Fatal(next, err)
	}
	if err := worker.Apply(ctx, next[0], queue.Transition{Complete: true}); err != nil {
		t.Fatal(err)
	}
	next, err = worker.Claim(ctx, "graph.run", "1", 2, time.Minute)
	if err != nil || len(next) != 1 || next[0].ID != model.JobID("run", "a-child") {
		t.Fatal(next, err)
	}
	if err := worker.Apply(ctx, next[0], queue.Transition{Complete: true}); err != nil {
		t.Fatal(err)
	}
	next, err = worker.Claim(ctx, "graph.run", "1", 2, time.Minute)
	if err != nil || len(next) != 0 {
		t.Fatal(next, err)
	}
	snap, err := graph.Snapshot(ctx, "run-other")
	if err != nil || snap.InFlight != 1 || snap.Terminal != 0 || snap.Nodes[2].Status != model.Pending {
		t.Fatal(snap, err)
	}
}

func TestGraphReadsNodesAndParentsInDeclaredOrder(t *testing.T) {
	ctx := context.Background()
	base, err := New()
	if err != nil {
		t.Fatal(err)
	}
	graph := base.Graphs()
	for _, run := range []string{"run-other", "run"} {
		spec := model.GraphSpec{ID: run, MaxNodes: 3, MaxParallel: 1}
		if err := graph.Create(ctx, spec, []model.NodeSpec{
			graphSpecNode(run, "z"), graphSpecNode(run, "a"),
		}); err != nil {
			t.Fatal(err)
		}
		if err := graph.Append(ctx, run, []model.NodeSpec{graphSpecNode(run, "join", "a", "z")}); err != nil {
			t.Fatal(err)
		}
	}
	snapshot, err := graph.Snapshot(ctx, "run")
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, node := range snapshot.Nodes {
		ids = append(ids, node.ID)
	}
	if !slices.Equal(ids, []string{"z", "a", "join"}) {
		t.Fatalf("nodes returned out of order: %v", ids)
	}
	parents, err := graph.Parents(ctx, "run", "join")
	want := []model.ParentRef{
		{ID: "a", JobID: model.JobID("run", "a")},
		{ID: "z", JobID: model.JobID("run", "z")},
	}
	if err != nil || !slices.Equal(parents, want) {
		t.Fatalf("parents=%v, err=%v, want %v", parents, err, want)
	}
}

func TestAwaitGraphWaitsForSeal(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	base, err := New()
	if err != nil {
		t.Fatal(err)
	}
	graph := base.Graphs()
	if _, err := graph.AwaitGraph(ctx, "run"); !errors.Is(err, model.ErrGraphAbsent) {
		t.Fatalf("missing graph: %v", err)
	}
	spec := model.GraphSpec{ID: "run", MaxNodes: 1, MaxParallel: 1}
	if err := graph.Create(ctx, spec, []model.NodeSpec{graphSpecNode("run", "a")}); err != nil {
		t.Fatal(err)
	}
	worker := graph.WorkerStore()
	jobs, err := worker.Claim(ctx, "graph.run", "1", 1, time.Minute)
	if err != nil || len(jobs) != 1 {
		t.Fatal(jobs, err)
	}
	if err := worker.Apply(ctx, jobs[0], queue.Transition{Complete: true}); err != nil {
		t.Fatal(err)
	}

	waitCtx, stopWaiting := context.WithTimeout(ctx, 10*time.Millisecond)
	defer stopWaiting()
	if _, err := graph.AwaitGraph(waitCtx, "run"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("unsealed graph: %v", err)
	}

	sealed := make(chan error, 1)
	go func() { sealed <- graph.Seal(ctx, "run") }()
	snapshot, err := graph.AwaitGraph(ctx, "run")
	if sealErr := <-sealed; sealErr != nil {
		t.Fatal(sealErr)
	}
	if err != nil || !snapshot.Done() || len(snapshot.Nodes) != 1 || snapshot.Nodes[0].Status != model.Succeeded {
		t.Fatal(snapshot, err)
	}
}

func TestGraphTerminalSignalFollowsCommit(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	base, err := New()
	if err != nil {
		t.Fatal(err)
	}
	graph := base.Graphs()
	spec := model.GraphSpec{ID: "run", MaxNodes: 1, MaxParallel: 1, Sealed: true}
	if err := graph.Create(ctx, spec, []model.NodeSpec{graphSpecNode(spec.ID, "a")}); err != nil {
		t.Fatal(err)
	}
	signal, release := base.graphResults.SubscribeResult(spec.ID)
	defer release()
	rollback := errors.New("rollback")
	if err := base.Transact(ctx, func(tx queue.Transaction) error {
		if err := graph.finish(ctx, tx, model.JobID(spec.ID, "a"), model.Succeeded, ""); err != nil {
			return err
		}
		return rollback
	}); !errors.Is(err, rollback) {
		t.Fatal(err)
	}
	select {
	case <-signal:
		t.Fatal("rolled back completion notified the waiter")
	default:
	}
	if err := graph.Cancel(ctx, spec.ID, "stop"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-signal:
	default:
		t.Fatal("committed cancellation did not notify the waiter")
	}
	snapshot, err := graph.AwaitGraph(ctx, spec.ID)
	if err != nil || !snapshot.Done() || snapshot.Nodes[0].Status != model.Cancelled {
		t.Fatal(snapshot, err)
	}
}
