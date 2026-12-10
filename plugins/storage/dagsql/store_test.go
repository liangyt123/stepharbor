package dagsql_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/liangyt123/stepharbor/internal/scenariotest"
	recordcodec "github.com/liangyt123/stepharbor/plugins/codec/record"
	dagsql "github.com/liangyt123/stepharbor/plugins/storage/dagsql"
	gormqueue "github.com/liangyt123/stepharbor/plugins/storage/gorm"
	redisqueue "github.com/liangyt123/stepharbor/plugins/storage/redis"
	"github.com/liangyt123/stepharbor/src/dag"
	"github.com/liangyt123/stepharbor/src/dag/model"
	"github.com/liangyt123/stepharbor/src/queue"
)

func TestIndependentDAG(t *testing.T) {
	for _, backend := range []string{"sqlite", "postgres", "mysql", "redis"} {
		t.Run(backend, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			must := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			var base queue.ResultReader
			var open func() dag.Store
			if backend == "redis" {
				addr := os.Getenv("STEPHARBOR_REDIS_TEST_ADDR")
				if addr == "" {
					t.Skip("requires Redis")
				}
				client := redis.NewClient(&redis.Options{Addr: addr})
				defer client.Close()
				q := redisqueue.Store{Client: client, Prefix: fmt.Sprintf("dag-test-%d", time.Now().UnixNano())}
				base = q
				open = func() dag.Store {
					store, err := redisqueue.NewGraphStore(q)
					must(err)
					return store
				}
			} else {
				db := scenariotest.Open(t, backend, "graph_jobs", "graph_events", "graph_results", "graph_dag_runs", "graph_dag_nodes", "graph_dag_edges")
				q := gormqueue.Store{DB: db, Tables: queue.TableNames{Jobs: "graph_jobs", Events: "graph_events", Results: "graph_results"}}
				base = q
				open = func() dag.Store {
					store, err := dagsql.New(q, "graph")
					must(err)
					must(store.EnsureTables(ctx))
					return store
				}
			}
			s := open()
			poll := func(id string) (dag.GraphSnapshot, bool, error) {
				t.Helper()
				poller, ok := s.(interface {
					SnapshotIfDone(context.Context, string) (dag.GraphSnapshot, bool, error)
				})
				if !ok {
					t.Fatal("durable adapter does not support terminal snapshot polling")
				}
				return poller.SnapshotIfDone(ctx, id)
			}
			expectPending := func(id string) {
				t.Helper()
				snapshot, done, err := poll(id)
				if err != nil || done || len(snapshot.Nodes) != 0 {
					t.Fatalf("unfinished graph %q: done=%v snapshot=%+v err=%v", id, done, snapshot, err)
				}
			}
			node := func(run, id string, parents ...string) dag.NodeSpec {
				return dag.NodeSpec{ID: id, Parents: parents, Job: queue.Job{ID: model.JobID(run, id), Kind: "dag-node", Version: "1", Subject: run, Payload: []byte("0"), ReadyAt: time.Now()}}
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
			if _, done, err := poll(run); done || !errors.Is(err, dag.ErrGraphAbsent) {
				t.Fatalf("missing graph: done=%v err=%v", done, err)
			}
			spec := dag.GraphSpec{ID: run, MaxNodes: 5, MaxParallel: 2}
			must(s.Create(ctx, spec, []dag.NodeSpec{node(run, "a"), node(run, "b"), node(run, "c", "a"), node(run, "d", "b", "c")}))
			expectPending(run)
			initial := claim(2)
			a, b := byID(initial, model.JobID(run, "a")), byID(initial, model.JobID(run, "b"))
			if jobs := claim(1); len(jobs) != 0 {
				t.Fatal("parallel budget exceeded")
			}
			finish(a)
			// No wave barrier: C is ready while B remains leased.
			c := byID(claim(1), model.JobID(run, "c"))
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
			expectPending(run)
			if err := s.Append(ctx, run, []dag.NodeSpec{node(run, "f")}); !errors.Is(err, dag.ErrGraphSealed) {
				t.Fatal(err)
			}
			finish(c)
			if jobs := claim(1); len(jobs) != 0 {
				t.Fatal("multi-parent node released early")
			}
			finish(b)
			finish(byID(claim(1), model.JobID(run, "d")))
			finish(byID(claim(1), model.JobID(run, "e")))
			snap, done, err := poll(run)
			must(err)
			if !done || !snap.Done() || snap.InFlight != 0 || snap.Terminal != 5 {
				t.Fatal(snap)
			}
			var result int
			must(base.LoadResult(ctx, model.JobID(run, "a"), &result, recordcodec.UnmarshalRecord))
			if result != 42 {
				t.Fatal(result)
			}

			// A duplicate or invalid append must roll back the entire batch.
			run = "rollback"
			spec = dag.GraphSpec{ID: run, MaxNodes: 5, MaxParallel: 2}
			must(s.Create(ctx, spec, []dag.NodeSpec{node(run, "a")}))
			if err := s.Append(ctx, run, []dag.NodeSpec{node(run, "b", "a"), node(run, "c", "unknown")}); err == nil {
				t.Fatal("invalid append accepted")
			}
			if err := s.Append(ctx, run, []dag.NodeSpec{node(run, "b", "c"), node(run, "c", "a")}); err == nil {
				t.Fatal("forward dependency accepted")
			}
			snap, err = s.Snapshot(ctx, run)
			must(err)
			if len(snap.Nodes) != 1 || snap.InFlight != 1 {
				t.Fatalf("partial append committed: %+v", snap)
			}
			if err := s.Create(ctx, spec, []dag.NodeSpec{node(run, "a")}); err == nil {
				t.Fatal("duplicate graph accepted")
			}
			finish(byID(claim(1), model.JobID(run, "a")))
			// Append after the graph temporarily becomes idle.
			expectPending(run)
			must(s.Append(ctx, run, []dag.NodeSpec{node(run, "b", "a")}))
			must(s.Seal(ctx, run))
			finish(byID(claim(1), model.JobID(run, "b")))

			// Concurrent terminal commits serialize on the run row. The
			// shared child is enqueued exactly once by the last parent.
			run = "concurrent"
			spec = dag.GraphSpec{ID: run, MaxNodes: 3, MaxParallel: 2, Sealed: true}
			must(s.Create(ctx, spec, []dag.NodeSpec{node(run, "a"), node(run, "b"), node(run, "c", "a", "b")}))
			initial = claim(2)
			var wg sync.WaitGroup
			errs := make(chan error, len(initial))
			for _, job := range initial {
				wg.Add(1)
				go func() {
					defer wg.Done()
					errs <- s.WorkerStore().Apply(ctx, job, queue.Transition{Complete: true, Result: []byte("42")})
				}()
			}
			wg.Wait()
			close(errs)
			for err := range errs {
				must(err)
			}
			ready := claim(2)
			if len(ready) != 1 {
				t.Fatalf("shared child must be issued once: %+v", ready)
			}
			finish(byID(ready, model.JobID(run, "c")))
			snap, err = s.Snapshot(ctx, run)
			must(err)
			if !snap.Done() || snap.Terminal != 3 {
				t.Fatal(snap)
			}

			// Cancelling queued and unadmitted nodes is one fenced operation.
			run = "cancel"
			spec = dag.GraphSpec{ID: run, MaxNodes: 4, MaxParallel: 2}
			must(s.Create(ctx, spec, []dag.NodeSpec{node(run, "a"), node(run, "b"), node(run, "c", "a"), node(run, "d", "b")}))
			initial = claim(2)
			a = byID(initial, model.JobID(run, "a"))
			b = byID(initial, model.JobID(run, "b"))
			finish(a)
			c = byID(claim(1), model.JobID(run, "c"))
			must(s.Cancel(ctx, run, "stop"))
			must(s.Cancel(ctx, run, "ignored"))
			for _, job := range []queue.Job{b, c} {
				if err := s.WorkerStore().Apply(ctx, job, queue.Transition{Complete: true, Result: []byte("42")}); !errors.Is(err, queue.ErrLeaseLost) {
					t.Fatalf("stale completion after cancel: %v", err)
				}
			}
			snap, err = s.Snapshot(ctx, run)
			must(err)
			if !snap.Done() || snap.InFlight != 0 || snap.Nodes[0].Status != dag.Succeeded || snap.Nodes[1].Status != dag.Cancelled || snap.Nodes[2].Status != dag.Cancelled || snap.Nodes[3].Status != dag.Cancelled || snap.Nodes[1].Error != "stop" {
				t.Fatal(snap)
			}
			if jobs := claim(1); len(jobs) != 0 {
				t.Fatal("cancelled work still ready")
			}

			run = "failure"
			spec = dag.GraphSpec{ID: run, MaxNodes: 5, MaxParallel: 2, Sealed: true}
			must(s.Create(ctx, spec, []dag.NodeSpec{node(run, "a"), node(run, "b"), node(run, "c", "a", "b"), node(run, "d", "c"), node(run, "e", "b")}))
			initial = claim(2)
			must(s.WorkerStore().Fail(ctx, byID(initial, model.JobID(run, "a")), errors.New("failure")))
			finish(byID(initial, model.JobID(run, "b")))
			finish(byID(claim(1), model.JobID(run, "e")))
			snap, err = s.Snapshot(ctx, run)
			must(err)
			if !snap.Done() || snap.InFlight != 0 || snap.Nodes[0].Status != dag.Failed || snap.Nodes[2].Status != dag.Blocked || snap.Nodes[3].Status != dag.Blocked || snap.Nodes[4].Status != dag.Succeeded {
				t.Fatal(snap)
			}

			// A wide release crosses the storage batch boundaries but only
			// admits the graph's available permits, in declared order.
			run = "wide-release"
			const children, permits = 260, 200
			spec = dag.GraphSpec{ID: run, MaxNodes: children + 2, MaxParallel: permits, Sealed: true}
			nodes := []dag.NodeSpec{node(run, "a"), node(run, "b")}
			for i := 0; i < children-1; i++ {
				nodes = append(nodes, node(run, fmt.Sprintf("child-%03d", i), "a"))
			}
			nodes = append(nodes, node(run, "blocked", "a", "b"))
			must(s.Create(ctx, spec, nodes))
			initial = claim(2)
			a = byID(initial, model.JobID(run, "a"))
			must(s.WorkerStore().Fail(ctx, byID(initial, model.JobID(run, "b")), errors.New("failure")))
			finish(a)
			if err := s.WorkerStore().Apply(ctx, a, queue.Transition{Complete: true, Result: []byte("42")}); !errors.Is(err, queue.ErrLeaseLost) {
				t.Fatalf("wide-release duplicate completion: %v", err)
			}
			snap, err = s.Snapshot(ctx, run)
			must(err)
			if snap.InFlight != permits || snap.Terminal != 3 || len(snap.Nodes) != len(nodes) {
				t.Fatalf("wide-release counters: in-flight=%d terminal=%d nodes=%d", snap.InFlight, snap.Terminal, len(snap.Nodes))
			}
			for i, child := range snap.Nodes[2 : len(snap.Nodes)-1] {
				want := dag.Pending
				if i < permits {
					want = dag.Queued
				}
				if child.Status != want || child.Remaining != 0 {
					t.Fatalf("child %s: status=%s remaining=%d, want %s and zero", child.ID, child.Status, child.Remaining, want)
				}
			}
			if last := snap.Nodes[len(snap.Nodes)-1]; last.Status != dag.Blocked {
				t.Fatalf("failed dependency was released: %+v", last)
			}
			must(s.Cancel(ctx, run, "stop"))
			snap, err = s.Snapshot(ctx, run)
			must(err)
			if !snap.Done() || snap.InFlight != 0 {
				t.Fatal("wide-release cancellation did not converge")
			}

			run = "batched-parents"
			spec = dag.GraphSpec{ID: run, MaxNodes: 265, MaxParallel: 2}
			nodes = nodes[:0]
			var parents []string
			for i := 129; i >= 0; i-- {
				id := fmt.Sprintf("input-%03d", i)
				parents = append(parents, id)
				nodes = append(nodes, node(run, id))
			}
			must(s.Create(ctx, spec, nodes))
			invalid := make([]dag.NodeSpec, 129)
			for i := range invalid[:128] {
				invalid[i] = node(run, fmt.Sprintf("extra-%03d", i))
			}
			invalid[128] = nodes[0]
			if err := s.Append(ctx, run, invalid); err == nil {
				t.Fatal("duplicate in second insert batch accepted")
			}
			must(s.Append(ctx, run, []dag.NodeSpec{node(run, "join", parents...), node(run, "final", "join", parents[0])}))
			snap, err = s.Snapshot(ctx, run)
			must(err)
			if len(snap.Nodes) != 132 || snap.Nodes[130].Remaining != 130 || snap.Nodes[131].Remaining != 2 {
				t.Fatalf("incorrect bulk append: node count=%d", len(snap.Nodes))
			}
			refs, err = s.Parents(ctx, run, "join")
			must(err)
			if len(refs) != len(parents) {
				t.Fatalf("parent count = %d, want %d", len(refs), len(parents))
			}
			for i, parent := range parents {
				if refs[i].ID != parent || refs[i].JobID != model.JobID(run, parent) {
					t.Fatalf("parent %d: %+v, want %s", i, refs[i], parent)
				}
			}
		})
	}
}
