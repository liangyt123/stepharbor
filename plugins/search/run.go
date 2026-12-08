package search

import (
	"context"
	"errors"
	"time"

	"github.com/liangyt123/stepharbor"
	"github.com/liangyt123/stepharbor/src/dag"
	"github.com/liangyt123/stepharbor/src/workflow"
)

// GraphRun describes the binding and initial nodes of one durable run.
// Resume only observes an existing graph; it never submits another graph.
type GraphRun[Q any] struct {
	Name    string
	Version string
	ID      string
	Limits  dag.Limits
	Nodes   []dag.Node[Q]
	Resume  bool
	Observe func(dag.GraphSnapshot) // Optional read-only progress observer.
}

// RunGraph owns a short-lived application for a sealed graph. It preserves
// BindDAG's identity and the caller's node plan and storage configuration.
func RunGraph[Q, R any](ctx context.Context, cfg stepharbor.Config, run GraphRun[Q], plan *workflow.Plan[dag.Task[Q, R], R]) (dag.Result[R], error) {
	return runGraph(ctx, cfg, run, plan, nil)
}

// RunExpandingGraph binds a checkpointed node-owned expansion plan before
// starting workers. The factory may capture the handle pointer in its
// durable expansion step; the pointer is populated before any step runs.
// External graph producers are not supported by this convenience API.
func RunExpandingGraph[Q, R any](ctx context.Context, cfg stepharbor.Config, run GraphRun[Q], build func(**stepharbor.GraphHandle[Q, R]) (*workflow.Plan[dag.Task[Q, R], R], error)) (dag.Result[R], error) {
	if build == nil {
		return dag.Result[R]{}, errors.New("search: graph plan factory required")
	}
	var graph *stepharbor.GraphHandle[Q, R]
	plan, err := build(&graph)
	if err != nil {
		return dag.Result[R]{}, err
	}
	return runGraph(ctx, cfg, run, plan, &graph)
}

func runGraph[Q, R any](ctx context.Context, cfg stepharbor.Config, run GraphRun[Q], plan *workflow.Plan[dag.Task[Q, R], R], expanding **stepharbor.GraphHandle[Q, R]) (result dag.Result[R], err error) {
	app, err := stepharbor.Open(ctx, cfg)
	if err != nil {
		return result, err
	}
	defer func() { err = errors.Join(err, app.Close()) }()
	graph, err := stepharbor.BindDAG(app, run.Name, run.Version, run.Limits, plan)
	if err != nil {
		return result, err
	}
	if expanding != nil {
		*expanding = graph
	}
	if err := app.Start(ctx); err != nil {
		return result, err
	}
	if !run.Resume {
		if expanding != nil {
			err = graph.Create(ctx, run.ID, run.Nodes)
		} else {
			err = graph.Submit(ctx, run.ID, run.Nodes)
		}
		if err != nil {
			return result, err
		}
	}
	if run.Observe != nil {
		watchCtx, cancel := context.WithCancel(ctx)
		done := make(chan struct{})
		go func() {
			defer close(done)
			ticker := time.NewTicker(5 * time.Second)
			defer ticker.Stop()
			for {
				if snapshot, e := graph.Snapshot(watchCtx, run.ID); e == nil {
					run.Observe(snapshot)
				}
				select {
				case <-watchCtx.Done():
					return
				case <-ticker.C:
				}
			}
		}()
		defer func() {
			cancel()
			<-done
			if err == nil {
				run.Observe(result.GraphSnapshot)
			}
		}()
	}
	if expanding != nil {
		return AwaitTerminal(ctx, graph, run.ID)
	}
	return graph.Await(ctx, run.ID)
}
