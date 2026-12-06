package dag_test

import (
	"context"
	"testing"
	"time"

	"stepharbor/internal/scenariotest"
	"stepharbor/src/dag"
	"stepharbor/src/orchestration"
	"stepharbor/src/queue"
	gormqueue "stepharbor/src/queue/gorm"
	"stepharbor/src/search"
	"stepharbor/src/workflow"
)

func TestDAGCheckpointReconstruction(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	db := scenariotest.Open(t, "sqlite", "dag_jobs", "dag_events", "dag_results", "dag_groups", "dag_children")
	base := gormqueue.Store{DB: db, Tables: queue.TableNames{Jobs: "dag_jobs", Events: "dag_events", Results: "dag_results"}}
	join, err := orchestration.NewSQL(base, "dag")
	must(err)
	must(join.EnsureTables(ctx))
	type task = dag.Task[int, int]
	type checkpoint = search.State[dag.State[int, int], task]
	child, err := workflow.Flow("dag-node", "1", func(n task) int { return n.Input },
		workflow.Transform("run", func(_ context.Context, n task) (task, error) {
			for _, p := range n.Parents {
				n.Input += p.Value
			}
			return n, nil
		}))
	must(err)
	build := func() *workflow.Plan[checkpoint, checkpoint] {
		p, err := dag.Build("dag-root", "1", dag.Limits{MaxNodes: 6, MaxParallel: 2, WaveTimeout: time.Minute},
			func(_ context.Context, _ []dag.Record[int, int], wave []dag.Record[int, int]) ([]dag.Node[int], error) {
				if len(wave) == 2 && wave[0].Node.ID == "a" {
					return []dag.Node[int]{
						{ID: "c", Input: 3, DependsOn: []string{"a", "b"}},
						{ID: "d", Input: 4, DependsOn: []string{"a"}},
						{ID: "e", Input: 5, DependsOn: []string{"c"}},
						{ID: "f", Input: 6, DependsOn: []string{"d"}},
					}, nil
				}
				return nil, nil
			}, child, join)
		must(err)
		return p
	}
	initial := dag.Initial[int, int]([]dag.Node[int]{{ID: "a", Input: 2}, {ID: "b", Input: 1}})
	parent := build()
	must(base.Transact(ctx, func(tx queue.Transaction) error {
		return parent.Enqueue(ctx, base, tx, "graph", "test", checkpoint{Data: initial}, time.Now())
	}))
	children := join.ChildStore()
	handleChild, err := child.Handler(base)
	must(err)
	// Reconstruct the parent plan before every transition, including while
	// waiting on a persisted group and after expansion is checkpointed.
	for i := 0; i < 7; i++ {
		parent = build()
		jobs, err := base.Claim(ctx, "dag-root.*", "1", 1, time.Minute)
		must(err)
		if len(jobs) != 1 {
			t.Fatalf("claim %d: %+v", i, jobs)
		}
		handle, err := parent.Handler(base)
		must(err)
		change, err := handle(ctx, jobs[0])
		must(err)
		must(base.Apply(ctx, jobs[0], change))
		if change.Wait == nil {
			continue
		}
		work, err := children.Claim(ctx, "dag-node.*", "1", 2, time.Minute)
		must(err)
		if len(work) == 0 {
			t.Fatal("missing child work")
		}
		for _, job := range work {
			tr, err := handleChild(ctx, job)
			if err != nil {
				t.Fatal(err)
			}
			must(children.Apply(ctx, job, tr))
		}
	}
	result, err := parent.LoadResult(ctx, base, "graph")
	must(err)
	got := dag.Project(result)
	if got.Status != search.Converged || got.Issued != 6 || got.Waves != 3 || got.Nodes[5].Value != 12 {
		t.Fatalf("result=%+v", got)
	}
}
