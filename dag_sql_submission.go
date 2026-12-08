package stepharbor

import (
	"context"
	"errors"

	"github.com/liangyt123/stepharbor/src/dag"
	"github.com/liangyt123/stepharbor/src/queue"
)

// createWithEffect retains the explicit atomic graph storage capability.
func (h *GraphHandle[Q, R]) createWithEffect(ctx context.Context, spec dag.GraphSpec, nodes []dag.NodeSpec, effect func(queue.Transaction) error) error {
	store, ok := h.store.(interface {
		CreateWithEffect(context.Context, dag.GraphSpec, []dag.NodeSpec, func(queue.Transaction) error) error
	})
	if !ok {
		return errors.New("stepharbor: graph storage does not support SQL submission")
	}
	return store.CreateWithEffect(ctx, spec, nodes, effect)
}
