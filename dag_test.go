package stepharbor_test

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"stepharbor"
	"stepharbor/src/dag"
	"stepharbor/src/recovery"
	"stepharbor/src/search"
	"stepharbor/src/workflow"
)

func TestDAGDynamicDiamondAndReopen(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cfg := stepharbor.Config{Storage: stepharbor.SQLite(filepath.Join(t.TempDir(), "dag.db")), Workers: 2}
	type task = dag.Task[int, int]
	child, err := workflow.Flow("dag-child", "1", func(s task) int { return s.Input },
		workflow.Transform("sum", func(_ context.Context, s task) (task, error) {
			for _, parent := range s.Parents {
				s.Input += parent.Value
			}
			return s, nil
		}))
	must(t, err)
	bind := func(app *stepharbor.App) (*stepharbor.Handle[[]dag.Node[int], dag.Result[int, int]], error) {
		return stepharbor.BindDAG(app, "dag-diamond", "1", dag.Limits{MaxNodes: 5, MaxParallel: 2, WaveTimeout: 5 * time.Second},
			func(_ context.Context, _ []dag.Record[int, int], wave []dag.Record[int, int]) ([]dag.Node[int], error) {
				if len(wave) == 1 && wave[0].Node.ID == "a" {
					return []dag.Node[int]{
						{ID: "b", Input: 2, DependsOn: []string{"a"}},
						{ID: "c", Input: 3, DependsOn: []string{"a"}},
						{ID: "d", Input: 4, DependsOn: []string{"c", "b"}},
					}, nil
				}
				return nil, nil
			}, child)
	}
	app, err := stepharbor.Open(ctx, cfg)
	must(t, err)
	defer app.Close()
	h, err := bind(app)
	must(t, err)
	must(t, app.Start(ctx))
	must(t, h.Submit(ctx, "graph", []dag.Node[int]{{ID: "a", Input: 1}}))
	got, err := h.Await(ctx, "graph")
	must(t, err)
	if got.Status != search.Converged || got.Issued != 4 || got.Waves != 3 || len(got.Nodes) != 4 || got.Nodes[3].Value != 11 {
		t.Fatalf("result=%+v", got)
	}
	if err := h.Submit(ctx, "graph", []dag.Node[int]{{ID: "different"}}); err == nil {
		t.Fatal("duplicate graph submission accepted")
	}
	must(t, app.Close())
	reopened, err := stepharbor.Open(ctx, cfg)
	must(t, err)
	defer reopened.Close()
	h, err = bind(reopened)
	must(t, err)
	must(t, reopened.Start(ctx))
	got, err = h.Await(ctx, "graph")
	must(t, err)
	if got.Status != search.Converged || got.Issued != 4 || got.Nodes[3].Value != 11 {
		t.Fatalf("restored=%+v", got)
	}
}

func TestDAGFailureDoesNotStopIndependentBranch(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cfg := stepharbor.Config{Storage: stepharbor.SQLite(filepath.Join(t.TempDir(), "failure.db")), Workers: 2}
	app, err := stepharbor.Open(ctx, cfg)
	must(t, err)
	defer app.Close()
	type task = dag.Task[int, int]
	child, err := workflow.Flow("dag-failure-child", "1", func(s task) int { return s.Input },
		workflow.Transform("run", func(_ context.Context, s task) (task, error) {
			if s.Input < 0 {
				return s, recovery.Permanent(errors.New("negative input"))
			}
			return s, nil
		}))
	must(t, err)
	h, err := stepharbor.BindDAG(app, "dag-failure", "1", dag.Limits{MaxNodes: 5, MaxParallel: 2, WaveTimeout: 5 * time.Second}, nil, child)
	must(t, err)
	must(t, app.Start(ctx))
	got, err := h.Run(ctx, "failure", []dag.Node[int]{
		{ID: "a", Input: -1},
		{ID: "b", Input: 2},
		{ID: "c", DependsOn: []string{"a", "b"}},
		{ID: "d", DependsOn: []string{"c"}},
		{ID: "e", Input: 5, DependsOn: []string{"b"}},
	})
	must(t, err)
	if got.Status != search.Converged || got.Issued != 3 || len(got.Nodes) != 5 ||
		got.Nodes[0].Status != dag.Failed || got.Nodes[1].Status != dag.Succeeded ||
		got.Nodes[2].Status != dag.Blocked || got.Nodes[3].Status != dag.Blocked ||
		got.Nodes[4].Status != dag.Succeeded {
		t.Fatalf("result=%+v", got)
	}
}
