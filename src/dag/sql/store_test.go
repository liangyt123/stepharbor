package sql_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"stepharbor/internal/scenariotest"
	"stepharbor/src/dag"
	dagsql "stepharbor/src/dag/sql"
	"stepharbor/src/queue"
	gormqueue "stepharbor/src/queue/gorm"
)

func TestIndependentDAG(t *testing.T) {
	for _, backend := range []string{"sqlite", "postgres", "mysql"} {
		t.Run(backend, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			must := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			db := scenariotest.Open(t, backend, "graph_jobs", "graph_events", "graph_results", "graph_dag_runs", "graph_dag_nodes", "graph_dag_edges")
			base := gormqueue.Store{DB: db, Tables: queue.TableNames{Jobs: "graph_jobs", Events: "graph_events", Results: "graph_results"}}
			open := func() *dagsql.Store {
				store, err := dagsql.New(base, "graph")
				must(err)
				must(store.EnsureTables(ctx))
				return store
			}
			s := open()
			node := func(run, id string, parents ...string) dag.NodeSpec {
				return dag.NodeSpec{ID: id, Parents: parents, Job: queue.Job{ID: dag.JobID(run, id), Kind: "dag-node", Version: "1", Subject: run, Payload: []byte("0"), ReadyAt: time.Now()}}
			}
			claim := func(n int) []queue.Job {
				t.Helper()
				jobs, err := s.WorkerStore().Claim(ctx, "dag-node", "1", n, time.Minute)
				must(err)
				return jobs
			}
			byID := func(jobs []queue.Job, id string) queue.Job {
				t.Helper()
				for _, job := range jobs {
					if job.ID == id {
						return job
					}
				}
				t.Fatalf("missing job %s: %+v", id, jobs)
				return queue.Job{}
			}
			finish := func(job queue.Job) {
				t.Helper()
				must(s.WorkerStore().Apply(ctx, job, queue.Transition{Complete: true, Result: []byte("42")}))
			}
			run := "diamond"
			spec := dag.GraphSpec{ID: run, MaxNodes: 5, MaxParallel: 2}
			must(s.Create(ctx, spec, []dag.NodeSpec{node(run, "a"), node(run, "b"), node(run, "c", "a"), node(run, "d", "b", "c")}))
			initial := claim(2)
			a, b := byID(initial, dag.JobID(run, "a")), byID(initial, dag.JobID(run, "b"))
			if jobs := claim(1); len(jobs) != 0 {
				t.Fatal("parallel budget exceeded")
			}
			finish(a)
			// No wave barrier: C is ready while B remains leased.
			c := byID(claim(1), dag.JobID(run, "c"))
			if err := s.WorkerStore().Apply(ctx, a, queue.Transition{Complete: true, Result: []byte("42")}); !errors.Is(err, queue.ErrLeaseLost) {
				t.Fatalf("duplicate completion: %v", err)
			}
			s = open()
			refs, err := s.Parents(ctx, run, "d")
			must(err)
			if len(refs) != 2 || refs[0].ID != "b" || refs[1].ID != "c" {
				t.Fatal(refs)
			}
			must(s.Append(ctx, run, []dag.NodeSpec{node(run, "e", "d")}))
			must(s.Seal(ctx, run))
			if err := s.Append(ctx, run, []dag.NodeSpec{node(run, "f")}); !errors.Is(err, dag.ErrGraphSealed) {
				t.Fatal(err)
			}
			finish(c)
			if jobs := claim(1); len(jobs) != 0 {
				t.Fatal("multi-parent node released early")
			}
			finish(b)
			finish(byID(claim(1), dag.JobID(run, "d")))
			finish(byID(claim(1), dag.JobID(run, "e")))
			snap, err := s.Snapshot(ctx, run)
			must(err)
			if !snap.Done() || snap.InFlight != 0 || snap.Terminal != 5 {
				t.Fatal(snap)
			}
			var result int
			must(base.LoadResult(ctx, dag.JobID(run, "a"), &result))
			if result != 42 {
				t.Fatal(result)
			}

			run = "failure"
			spec = dag.GraphSpec{ID: run, MaxNodes: 5, MaxParallel: 2, Sealed: true}
			must(s.Create(ctx, spec, []dag.NodeSpec{node(run, "a"), node(run, "b"), node(run, "c", "a", "b"), node(run, "d", "c"), node(run, "e", "b")}))
			initial = claim(2)
			must(s.WorkerStore().Fail(ctx, byID(initial, dag.JobID(run, "a")), errors.New("failure")))
			finish(byID(initial, dag.JobID(run, "b")))
			finish(byID(claim(1), dag.JobID(run, "e")))
			snap, err = s.Snapshot(ctx, run)
			must(err)
			if !snap.Done() || snap.InFlight != 0 || snap.Nodes[0].Status != dag.Failed || snap.Nodes[2].Status != dag.Blocked || snap.Nodes[3].Status != dag.Blocked || snap.Nodes[4].Status != dag.Succeeded {
				t.Fatal(snap)
			}
		})
	}
}
