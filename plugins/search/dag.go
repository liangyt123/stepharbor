package search

import (
	"context"
	"fmt"
	"time"

	"github.com/liangyt123/stepharbor/src/dag"
	"github.com/liangyt123/stepharbor/src/dag/model"
)

// Expansion is the existing graph handle's topology contract. No new
// graph store, scheduler, worker or execution lifecycle is introduced.
type Expansion[Q any] interface {
	Snapshot(context.Context, string) (dag.GraphSnapshot, error)
	Append(context.Context, string, []dag.Node[Q]) error
}

// AppendOnce reconciles a checkpointed expansion by its stable node IDs.
// Callers MUST derive identical inputs and dependencies from the durable
// checkpoint on every retry and own the node ID namespace. This helper
// cannot establish payload equivalence from a snapshot. Partial presence
// is an error, never an instruction to append the missing subset.
func AppendOnce[Q any](ctx context.Context, graph Expansion[Q], id string, nodes []dag.Node[Q]) error {
	if len(nodes) == 0 {
		return fmt.Errorf("search: empty expansion")
	}
	ids := make(map[string]bool, len(nodes))
	for _, node := range nodes {
		if !model.ValidID(node.ID) || ids[node.ID] {
			return fmt.Errorf("search: invalid expansion node ID")
		}
		ids[node.ID] = true
	}
	present := func() (int, error) {
		snapshot, err := graph.Snapshot(ctx, id)
		if err != nil {
			return 0, err
		}
		count := 0
		for _, node := range snapshot.Nodes {
			if ids[node.ID] {
				count++
			}
		}
		return count, nil
	}
	n, err := present()
	if err != nil {
		return err
	}
	if n == len(nodes) {
		return nil
	}
	if n != 0 {
		return fmt.Errorf("search: partially present expansion")
	}
	if err := graph.Append(ctx, id, nodes); err != nil {
		if n, checkErr := present(); checkErr == nil && n == len(nodes) {
			return nil
		}
		return err
	}
	return nil
}

type TerminalGraph[R any] interface {
	Snapshot(context.Context, string) (dag.GraphSnapshot, error)
	Seal(context.Context, string) error
	Await(context.Context, string) (dag.Result[R], error)
}

// AwaitTerminal observes a graph whose expansion is entirely owned by its
// nodes. When every node is terminal no node can append again, so an open
// graph may be sealed. Do NOT use this for graphs with external producers.
// The wait neither occupies a worker nor cancels the graph on timeout.
func AwaitTerminal[R any](ctx context.Context, graph TerminalGraph[R], id string) (dag.Result[R], error) {
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	for {
		snapshot, err := graph.Snapshot(ctx, id)
		if err != nil {
			return dag.Result[R]{}, err
		}
		if snapshot.Done() {
			return graph.Await(ctx, id)
		}
		if !snapshot.Sealed && len(snapshot.Nodes) > 0 && snapshot.Terminal == len(snapshot.Nodes) {
			if err := graph.Seal(ctx, id); err != nil {
				return dag.Result[R]{}, err
			}
			continue
		}
		select {
		case <-ctx.Done():
			return dag.Result[R]{}, ctx.Err()
		case <-ticker.C:
		}
	}
}
