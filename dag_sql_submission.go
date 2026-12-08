package stepharbor

import (
	"context"
	"errors"

	"gorm.io/gorm"

	"github.com/liangyt123/stepharbor/src/dag"
	"github.com/liangyt123/stepharbor/src/queue"
)

// SubmitSQL admits a sealed graph and database-only domain writes atomically.
// A callback must use only the supplied GORM transaction; it must not commit,
// call the application or perform external effects. Redis and other stores
// without the explicit effect capability reject the call before invoking it.
func (h *GraphHandle[Q, R]) SubmitSQL(ctx context.Context, id string, nodes []dag.Node[Q], write func(*gorm.DB) error) error {
	if write == nil {
		return errors.New("stepharbor: SQL write required")
	}
	store, ok := h.store.(interface {
		CreateWithEffect(context.Context, dag.GraphSpec, []dag.NodeSpec, func(queue.Transaction) error) error
	})
	if !ok {
		return errors.New("stepharbor: graph storage does not support SQL submission")
	}
	ctx, end, err := h.begin(ctx, id)
	if err != nil {
		return err
	}
	defer end()
	specs, err := h.specs(ctx, id, nodes)
	if err != nil {
		return err
	}
	return store.CreateWithEffect(ctx, dag.GraphSpec{ID: h.RunID(id), MaxNodes: h.limits.MaxNodes, MaxParallel: h.limits.MaxParallel, Sealed: true}, specs, func(tx queue.Transaction) error {
		db, ok := tx.(*gorm.DB)
		if !ok || db == nil {
			return errors.New("stepharbor: graph SQL submission requires a GORM transaction")
		}
		return write(db)
	})
}
