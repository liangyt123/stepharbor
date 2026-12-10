package orchestration

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/liangyt123/stepharbor/internal/scenariotest"
	gormqueue "github.com/liangyt123/stepharbor/plugins/storage/gorm"
	"github.com/liangyt123/stepharbor/src/dag"
	"github.com/liangyt123/stepharbor/src/orchestration"
	"github.com/liangyt123/stepharbor/src/queue"
)

func TestBatchLeaseTakeoverAndCancel(t *testing.T) {
	const prefix, route = "batch_lease_test", "child.~join-run"
	db := scenariotest.Open(t, "postgres", prefix+"_jobs", prefix+"_events", prefix+"_results", prefix+"_groups", prefix+"_children", prefix+"_cancellations")
	base := gormqueue.Store{DB: db, Tables: queue.TableNames{Jobs: prefix + "_jobs"}}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	s, err := NewSQL(base, prefix)
	must(err)
	must(s.EnsureTables(ctx))
	backend := s.WithBatchLease(route, "1")
	job := func(id, kind string) queue.Job {
		return queue.Job{ID: id, Kind: kind, Version: "1", Subject: "request", Payload: []byte("input"), ReadyAt: time.Now()}
	}
	must(base.Transact(ctx, func(tx queue.Transaction) error { return base.Enqueue(ctx, tx, job("parent", "parent")) }))
	claim := func(kind string) queue.Job {
		t.Helper()
		jobs, err := base.Claim(ctx, kind, "1", 2, time.Minute)
		must(err)
		if len(jobs) != 1 {
			t.Fatalf("claimed %v", jobs)
		}
		return jobs[0]
	}
	parent := claim("parent")
	group := orchestration.NewGroup(parent.ID, parent.Generation, parent.ReplayCount, time.Now().Add(time.Minute))
	a, b := group.ChildID(0), group.ChildID(1)
	spawn := backend.SpawnTransition(group, []queue.Job{job(a, "child.compute"), job(b, "child.compute")})
	must(base.Apply(ctx, parent, queue.Transition{Wait: group.Wait(), Effect: spawn.Effect, KeepPayload: true}))
	owner := claim(route)
	state, err := backend.LoadRun(ctx, owner)
	must(err)
	if state.Revision != 0 || len(state.Nodes) != 2 || state.Nodes[0].Job.ID != a || state.Nodes[1].Job.ID != b {
		t.Fatal(state)
	}
	finished := func(id, value string) []dag.RunCheckpoint {
		return []dag.RunCheckpoint{{JobID: id, Status: dag.Succeeded, Attempts: 1, Result: []byte(value)}}
	}
	must(backend.CheckpointRun(ctx, owner, 0, finished(a, "first")))
	if _, err := s.Results(ctx, group); !errors.Is(err, orchestration.ErrPending) {
		t.Fatalf("partial checkpoint released join: %v", err)
	}
	must(db.Table(prefix+"_jobs").Where("id = ?", owner.ID).UpdateColumn("lease_until", time.Now().Add(-time.Second)).Error)
	recovered := claim(route)
	state, err = backend.LoadRun(ctx, recovered)
	must(err)
	if state.Revision != 1 || len(state.Nodes) != 1 || state.Nodes[0].Job.ID != b {
		t.Fatal(state)
	}
	for _, attempt := range []struct {
		owner    queue.Job
		revision int64
	}{
		{owner, state.Revision}, {recovered, 0},
	} {
		if err := backend.CheckpointRun(ctx, attempt.owner, attempt.revision, finished(b, "stale")); !errors.Is(err, queue.ErrLeaseLost) {
			t.Fatalf("stale checkpoint: %v", err)
		}
	}
	must(db.Exec("INSERT INTO batch_lease_test_results (job_id, payload) VALUES (?, ?)", b, []byte("conflict")).Error)
	if err := backend.CheckpointRun(ctx, recovered, 1, finished(b, "conflict")); err == nil {
		t.Fatal("conflicting result should roll back the checkpoint")
	}
	must(db.Exec("DELETE FROM batch_lease_test_results WHERE job_id = ?", b).Error)
	must(db.Exec("INSERT INTO batch_lease_test_events (job_id, event_key, payload, received_at) VALUES (?, ?, ?, ?)",
		parent.ID, group.Key(), []byte("conflicting wake"), time.Now()).Error)
	if err := backend.CheckpointRun(ctx, recovered, 1, finished(b, "last")); !errors.Is(err, gormqueue.ErrEventConflict) {
		t.Fatalf("event conflict should roll back the checkpoint: %v", err)
	}
	must(db.Exec("DELETE FROM batch_lease_test_events WHERE job_id = ? AND event_key = ?", parent.ID, group.Key()).Error)
	state, err = backend.LoadRun(ctx, recovered)
	must(err)
	if state.Revision != 1 || len(state.Nodes) != 1 || state.Nodes[0].Job.ID != b {
		t.Fatalf("partially committed checkpoint: %+v", state)
	}
	n, err := s.Cancel(ctx, group, "stop")
	must(err)
	if n != 1 {
		t.Fatalf("cancelled %d children", n)
	}
	if err := backend.CheckpointRun(ctx, recovered, 1, finished(b, "cancelled")); !errors.Is(err, queue.ErrLeaseLost) {
		t.Fatalf("cancelled checkpoint: %v", err)
	}
	results, err := s.Results(ctx, group)
	must(err)
	if len(results) != 2 || string(results[0].Payload) != "first" || !results[1].Cancelled || results[1].Error != "stop" {
		t.Fatal(results)
	}
	if _, err := s.Decision(ctx, group); err != nil {
		t.Fatalf("missing terminal decision: %v", err)
	}
	parent = claim("parent")
	if parent.WaitKey != group.Key() {
		t.Fatalf("join did not wake the original wait: %+v", parent)
	}
}
