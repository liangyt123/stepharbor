package stepharbor

import (
	"context"
	"errors"

	"stepharbor/src/dag"
	"stepharbor/src/search"
	"stepharbor/src/workflow"
)

// BindDAG registers a durable dynamic dependency graph and a shared child
// workflow. Nodes are declared in topological order and can be appended by
// expand after each joined wave. Register before App.Start.
func BindDAG[Q, R any](a *App, name, version string, limits dag.Limits, expand dag.Expand[Q, R], child *workflow.Plan[dag.Task[Q, R], R]) (*Handle[[]dag.Node[Q], dag.Result[Q, R]], error) {
	if a == nil {
		return nil, errors.New("stepharbor: application is required")
	}
	p, err := dag.Build(name, version, limits, expand, child, a.backend.join)
	if err != nil {
		return nil, err
	}
	h, err := bindJoined(a, p, child, func(nodes []dag.Node[Q]) search.State[dag.State[Q, R], dag.Task[Q, R]] {
		return search.State[dag.State[Q, R], dag.Task[Q, R]]{Data: dag.Initial[Q, R](nodes)}
	})
	if err != nil {
		return nil, err
	}
	return &Handle[[]dag.Node[Q], dag.Result[Q, R]]{
		app: h.app, name: h.name, version: h.version, newJob: h.newJob,
		await: func(ctx context.Context, id string) (dag.Result[Q, R], error) {
			result, err := h.await(ctx, id)
			if err != nil {
				return dag.Result[Q, R]{}, err
			}
			return dag.Project(result), nil
		},
	}, nil
}
