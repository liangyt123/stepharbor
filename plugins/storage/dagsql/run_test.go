package dagsql

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/liangyt123/stepharbor/internal/scenariotest"
	gormqueue "github.com/liangyt123/stepharbor/plugins/storage/gorm"
	"github.com/liangyt123/stepharbor/src/dag"
	"github.com/liangyt123/stepharbor/src/dag/model"
	"github.com/liangyt123/stepharbor/src/queue"
)

func TestRunLeaseTakeoverAndCancel(t *testing.T) {
	const prefix, kind, run = "lease_test", "graph.~dag-run", "run"
	db := scenariotest.Open(t, "postgres", prefix+"_jobs", prefix+"_events", prefix+"_results", prefix+"_dag_runs", prefix+"_dag_nodes", prefix+"_dag_edges")
	base := gormqueue.Store{DB: db, Tables: queue.TableNames{Jobs: prefix + "_jobs"}}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	open := func() dag.RunLeaseStore {
		s, err := New(base, prefix)
		must(err)
		return s.WithRunLease(kind, "1")
	}
	s, err := New(base, prefix)
	must(err)
	must(s.EnsureTables(ctx))
	runner := open()
	makeNode := func(id string, parents ...string) dag.NodeSpec {
		return dag.NodeSpec{ID: id, Parents: parents, Job: queue.Job{ID: model.JobID(run, id), Subject: run, Kind: "graph.compute", Version: "1", ReadyAt: time.Now(), Payload: []byte("input")}}
	}
	a, b := makeNode("a"), makeNode("b", "a")
	must(runner.Create(ctx, dag.GraphSpec{ID: run, MaxNodes: 2, MaxParallel: 1, Sealed: true}, []dag.NodeSpec{a, b}))
	var count int64
	must(db.Table(prefix + "_jobs").Count(&count).Error)
	if count != 1 {
		t.Fatalf("expected one graph lease job, got %d queue jobs", count)
	}
	claim := func() queue.Job {
		t.Helper()
		jobs, err := base.Claim(ctx, kind, "1", 2, time.Minute)
		must(err)
		if len(jobs) != 1 {
			t.Fatalf("claimed %v", jobs)
		}
		return jobs[0]
	}
	old := claim()
	state, err := runner.LoadRun(ctx, old)
	must(err)
	if state.Revision != 0 || state.Nodes[1].Remaining != 1 {
		t.Fatal(state)
	}
	changes := []dag.RunCheckpoint{{JobID: a.Job.ID, Status: dag.Succeeded, Result: []byte("one")}, {JobID: b.Job.ID, Status: dag.Pending}}
	must(runner.CheckpointRun(ctx, old, state.Revision, changes))
	must(db.Table(prefix+"_jobs").Where("id = ?", old.ID).Update("lease_until", time.Now().Add(-time.Second)).Error)
	current := claim()
	resumed := open()
	state, err = resumed.LoadRun(ctx, current)
	must(err)
	if current.Fence <= old.Fence || state.Revision != 1 || state.Nodes[0].Status != dag.Succeeded ||
		string(state.Nodes[0].Result) != "one" || state.Nodes[1].Remaining != 0 {
		t.Fatalf("takeover lost checkpoint: %+v, jobs: %v %v", state, old.Fence, current.Fence)
	}
	terminal := []dag.RunCheckpoint{{JobID: b.Job.ID, Status: dag.Succeeded, Result: []byte("two")}}
	if err := runner.CheckpointRun(ctx, old, state.Revision, terminal); !errors.Is(err, queue.ErrLeaseLost) {
		t.Fatalf("expired owner committed: %v", err)
	}
	if err := resumed.CheckpointRun(ctx, current, state.Revision-1, terminal); !errors.Is(err, queue.ErrLeaseLost) {
		t.Fatalf("stale checkpoint revision committed: %v", err)
	}
	// A unique-key failure rolls back the graph revision and node status too.
	must(db.Exec("INSERT INTO lease_test_results (job_id, payload) VALUES (?, ?)", b.Job.ID, []byte("conflict")).Error)
	if err := resumed.CheckpointRun(ctx, current, state.Revision, terminal); err == nil {
		t.Fatal("checkpoint committed with conflicting result")
	}
	must(db.Exec("DELETE FROM lease_test_results WHERE job_id = ?", b.Job.ID).Error)
	state, err = resumed.LoadRun(ctx, current)
	must(err)
	if state.Revision != 1 || state.Nodes[1].Status != dag.Pending {
		t.Fatalf("partially committed checkpoint: %+v", state)
	}
	must(resumed.Cancel(ctx, run, "stop"))
	if err := resumed.CheckpointRun(ctx, current, state.Revision, terminal); !errors.Is(err, queue.ErrLeaseLost) {
		t.Fatalf("cancelled owner committed: %v", err)
	}
	snapshot, err := resumed.Snapshot(ctx, run)
	must(err)
	if !snapshot.Done() || snapshot.Nodes[0].Status != dag.Succeeded || snapshot.Nodes[1].Status != dag.Cancelled {
		t.Fatal(snapshot)
	}
}
