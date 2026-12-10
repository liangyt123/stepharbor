package dagsql_test

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"gorm.io/gorm"

	"github.com/liangyt123/stepharbor/internal/scenariotest"
	recordcodec "github.com/liangyt123/stepharbor/plugins/codec/record"
	"github.com/liangyt123/stepharbor/plugins/storage/dagsql"
	gormqueue "github.com/liangyt123/stepharbor/plugins/storage/gorm"
	"github.com/liangyt123/stepharbor/src/dag"
	"github.com/liangyt123/stepharbor/src/dag/model"
	"github.com/liangyt123/stepharbor/src/queue"
)

func TestSQLDAGBatchCompletion(t *testing.T) {
	for _, backend := range []string{"sqlite", "postgres", "mysql"} {
		t.Run(backend, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			db := scenariotest.Open(t, backend, "batch_graph_jobs", "batch_graph_events", "batch_graph_results", "BatchGraph_dag_runs", "BatchGraph_dag_nodes", "BatchGraph_dag_edges")
			base := gormqueue.Store{DB: db, Tables: queue.TableNames{Jobs: "batch_graph_jobs", Events: "batch_graph_events", Results: "batch_graph_results"}}
			store, err := dagsql.New(base, "BatchGraph")
			mustDAG(t, err)
			mustDAG(t, store.EnsureTables(ctx))
			worker := store.WorkerStore()
			batch := worker.(queue.BatchApplier)
			node := func(run, id string, parents ...string) dag.NodeSpec {
				return dag.NodeSpec{ID: id, Parents: parents, Job: queue.Job{
					ID: model.JobID(run, id), Kind: "batch-node", Version: "1",
					Subject: "same-subject-across-graphs", Payload: []byte("0"), ReadyAt: time.Now(),
				}}
			}
			claim := func(size int) map[string]queue.ApplyItem {
				t.Helper()
				jobs, err := worker.Claim(ctx, "batch-node", "1", size, time.Minute)
				mustDAG(t, err)
				out := make(map[string]queue.ApplyItem, len(jobs))
				for _, job := range jobs {
					out[job.ID] = queue.ApplyItem{Job: job, Transition: queue.Transition{Complete: true, Result: []byte("42")}}
				}
				return out
			}
			a := model.JobID("fanin", "a")
			b := model.JobID("fanin", "b")
			c := model.JobID("fanin", "c")
			join := model.JobID("fanin", "join")
			other := model.JobID("other", "a")
			mustDAG(t, store.Create(ctx, dag.GraphSpec{ID: "fanin", MaxNodes: 4, MaxParallel: 3, Sealed: true},
				[]dag.NodeSpec{node("fanin", "a"), node("fanin", "b"), node("fanin", "c"), node("fanin", "join", "c", "a", "b")}))
			mustDAG(t, store.Create(ctx, dag.GraphSpec{ID: "other", MaxNodes: 1, MaxParallel: 1, Sealed: true}, []dag.NodeSpec{node("other", "a")}))
			refs, err := store.Parents(ctx, "fanin", "join")
			mustDAG(t, err)
			if len(refs) != 3 || refs[0].JobID != c || refs[1].JobID != a || refs[2].JobID != b {
				t.Fatalf("parents out of declaration order: %+v", refs)
			}
			refs, err = store.Parents(ctx, "fanin", "a")
			mustDAG(t, err)
			if refs == nil || len(refs) != 0 {
				t.Fatalf("root parents: %+v", refs)
			}
			if _, err := store.Parents(ctx, "fanin", "absent"); !errors.Is(err, gorm.ErrRecordNotFound) {
				t.Fatalf("missing node: %v", err)
			}
			if err := store.LoadGraphParentResults(ctx, "fanin", "join", func(int, int, string, []byte) error { return nil }); !errors.Is(err, queue.ErrResultPending) {
				t.Fatalf("uncommitted parents: %v", err)
			}
			jobs := claim(4)
			if len(jobs) != 4 {
				t.Fatal(jobs)
			}
			stale := jobs[c]
			continuation := worker.(queue.ContinuationStore)
			next, err := continuation.Advance(ctx, stale.Job, queue.Transition{Next: "batch-node", KeepPayload: true}, time.Minute)
			mustDAG(t, err)
			if _, err := continuation.Advance(ctx, next, queue.Transition{Complete: true}, time.Minute); err == nil {
				t.Fatal("Advance accepted a terminal transition")
			}
			outcomes := batch.ApplyBatch(ctx, []queue.ApplyItem{jobs[a], stale, jobs[b], jobs[other]})
			if outcomes[0] != nil || !errors.Is(outcomes[1], queue.ErrLeaseLost) || outcomes[2] != nil || outcomes[3] != nil {
				t.Fatalf("wrong per-job outcomes: %v", outcomes)
			}
			snapshot, err := store.Snapshot(ctx, "fanin")
			mustDAG(t, err)
			if snapshot.Terminal != 2 || snapshot.InFlight != 1 || snapshot.Nodes[3].Remaining != 1 || len(claim(1)) != 0 {
				t.Fatalf("stale fence changed the fan-in: %+v", snapshot)
			}
			mustDAG(t, worker.(queue.LeaseReleaser).ReleaseUnstarted(ctx, next))
			reclaimed := claim(1)[c]
			if reclaimed.Job.Fence <= next.Fence || reclaimed.Job.Generation != next.Generation {
				t.Fatalf("released checkpoint was not reclaimed with a new fence: %+v", reclaimed.Job)
			}
			mustDAG(t, worker.Apply(ctx, reclaimed.Job, reclaimed.Transition))
			var hydrated int
			mustDAG(t, store.LoadGraphParentResults(ctx, "fanin", "join", func(i, count int, id string, raw []byte) error {
				if i != hydrated || count != 3 || id != []string{"c", "a", "b"}[i] || string(raw) != "42" {
					t.Fatalf("parent %d of %d: %s = %s", i, count, id, raw)
				}
				hydrated++
				return nil
			}))
			if hydrated != 3 {
				t.Fatalf("hydrated %d parents", hydrated)
			}
			ready := claim(2)
			if len(ready) != 1 || ready[join].Job.ID != join {
				t.Fatalf("shared child must be admitted once: %+v", ready)
			}
			mustDAG(t, worker.Apply(ctx, ready[join].Job, ready[join].Transition))
			for _, run := range []string{"fanin", "other"} {
				snapshot, err := store.Snapshot(ctx, run)
				mustDAG(t, err)
				if !snapshot.Done() || snapshot.InFlight != 0 {
					t.Fatal(snapshot)
				}
			}
			var result int
			mustDAG(t, base.LoadResult(ctx, b, &result, recordcodec.UnmarshalRecord))
			if result != 42 {
				t.Fatal(result)
			}

			// Force a dependency accounting error after the queue writes.
			run := "rollback"
			mustDAG(t, store.Create(ctx, dag.GraphSpec{ID: run, MaxNodes: 3, MaxParallel: 2, Sealed: true},
				[]dag.NodeSpec{node(run, "a"), node(run, "b"), node(run, "join", "a", "b")}))
			jobA, jobB := model.JobID(run, "a"), model.JobID(run, "b")
			jobs = claim(2)
			child := db.Table("BatchGraph_dag_nodes").Where("id = ?", model.JobID(run, "join"))
			mustDAG(t, child.UpdateColumn("remaining", 1).Error)
			outcomes = batch.ApplyBatch(ctx, []queue.ApplyItem{jobs[jobA], jobs[jobB]})
			if outcomes[0] == nil || outcomes[1] == nil {
				t.Fatalf("batch acknowledged a rolled back completion: %v", outcomes)
			}
			snapshot, err = store.Snapshot(ctx, run)
			mustDAG(t, err)
			if snapshot.Terminal != 0 || snapshot.InFlight != 2 {
				t.Fatalf("partially committed DAG transition: %+v", snapshot)
			}
			var persisted int64
			mustDAG(t, db.Table("batch_graph_results").Where("job_id IN ?", []string{jobA, jobB}).Count(&persisted).Error)
			if persisted != 0 {
				t.Fatalf("partially committed queue results: %d", persisted)
			}
			mustDAG(t, db.Table("BatchGraph_dag_nodes").Where("id = ?", model.JobID(run, "join")).UpdateColumn("remaining", 2).Error)
			withEffect := jobs[jobA]
			effectErr := errors.New("application effect failed")
			withEffect.Transition.Effect = func(queue.Transaction) error { return effectErr }
			outcomes = batch.ApplyBatch(ctx, []queue.ApplyItem{withEffect, jobs[jobB]})
			if !errors.Is(outcomes[0], effectErr) || outcomes[1] != nil {
				t.Fatalf("application effect did not have an isolated transaction: %v", outcomes)
			}
			mustDAG(t, worker.Apply(ctx, jobs[jobA].Job, jobs[jobA].Transition))
			mustDAG(t, store.Cancel(ctx, run, "test cleanup"))

			for i := range 5 {
				run := fmt.Sprintf("cancel-%d", i)
				mustDAG(t, store.Create(ctx, dag.GraphSpec{ID: run, MaxNodes: 3, MaxParallel: 2, Sealed: true},
					[]dag.NodeSpec{node(run, "a"), node(run, "b"), node(run, "join", "a", "b")}))
				jobs := claim(2)
				a, b := jobs[model.JobID(run, "a")], jobs[model.JobID(run, "b")]
				done := make(chan []error, 1)
				go func() { done <- batch.ApplyBatch(ctx, []queue.ApplyItem{a, b}) }()
				mustDAG(t, store.Cancel(ctx, run, "stop"))
				outcomes := <-done
				if (outcomes[0] == nil) != (outcomes[1] == nil) {
					t.Fatalf("cancellation split the batch: %v", outcomes)
				}
				for _, err := range outcomes {
					if err != nil && !errors.Is(err, queue.ErrLeaseLost) {
						t.Fatalf("completion racing cancellation: %v", err)
					}
				}
				snapshot, err := store.Snapshot(ctx, run)
				mustDAG(t, err)
				if !snapshot.Done() || snapshot.InFlight != 0 || snapshot.Nodes[2].Status != dag.Cancelled || len(claim(1)) != 0 {
					t.Fatalf("invalid state after racing cancellation: %+v", snapshot)
				}
			}
		})
	}
}

func mustDAG(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
