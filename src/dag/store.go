package dag

import (
	"context"

	"github.com/liangyt123/stepharbor/src/dag/model"
	"github.com/liangyt123/stepharbor/src/queue"
)

type Store = model.Store
type GraphSpec = model.GraphSpec
type NodeSpec = model.NodeSpec
type ParentRef = model.ParentRef
type GraphNode = model.GraphNode
type GraphSnapshot = model.GraphSnapshot

var (
	ErrGraphExists = model.ErrGraphExists
	ErrGraphSealed = model.ErrGraphSealed
	ErrGraphAbsent = model.ErrGraphAbsent
)

const Queued = model.Queued

// EffectStore supports atomic graph admission and an adapter-specific effect.
type EffectStore interface {
	Store
	CreateWithEffect(context.Context, GraphSpec, []NodeSpec, func(queue.Transaction) error) error
}
