package search

import (
	"context"
	"fmt"

	"github.com/liangyt123/stepharbor"
	"github.com/liangyt123/stepharbor/src/dag"
	"github.com/liangyt123/stepharbor/src/workflow"
)

// JoinBranches appends ordered candidate subgraphs and one join node.
// Each branch's final node is its output dependency; internal dependencies
// and additional external dependencies remain explicit in the caller.
// A branch must be nonempty and its tail must depend (directly or
// transitively) on every node in that branch that the join requires.
// Existing join dependencies retain their order. The graph store validates
// the actual topology.
func JoinBranches[Q, C any](join dag.Node[Q], candidates []C, build func(int, C) []dag.Node[Q]) []dag.Node[Q] {
	var nodes []dag.Node[Q]
	deps := append([]string(nil), join.DependsOn...)
	for i, candidate := range candidates {
		branch := build(i, candidate)
		if len(branch) == 0 {
			return []dag.Node[Q]{}
		}
		nodes = append(nodes, branch...)
		deps = append(deps, branch[len(branch)-1].ID)
	}
	join.DependsOn = deps
	return append(nodes, join)
}

// ExpansionDecision is a pure projection of an already checkpointed
// result: append a batch, seal, or do nothing.
type ExpansionDecision[Q any] struct {
	Nodes []dag.Node[Q]
	Seal  bool
}

// ExpansionStage executes the caller's deterministic topology decision in
// a separate durable workflow step, using the existing graph handle.
// Place after the stage that checkpoints the input/result used by decide.
// It neither performs candidate evaluation nor creates another scheduler.
func ExpansionStage[Q, R any](name string, graph **stepharbor.GraphHandle[Q, R], decide func(dag.Task[Q, R]) ExpansionDecision[Q]) workflow.Stage[dag.Task[Q, R]] {
	return workflow.Transform(name, func(ctx context.Context, t dag.Task[Q, R]) (dag.Task[Q, R], error) {
		if graph == nil || *graph == nil || decide == nil {
			return t, fmt.Errorf("search: expansion graph and decision required")
		}
		d := decide(t)
		if d.Seal && len(d.Nodes) > 0 {
			return t, fmt.Errorf("search: cannot append and seal in one decision")
		}
		if d.Seal {
			return t, (*graph).Seal(ctx, t.GraphID)
		}
		if d.Nodes != nil {
			return t, AppendOnce(ctx, *graph, t.GraphID, d.Nodes)
		}
		return t, nil
	})
}
