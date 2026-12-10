package dag

import (
	"context"
	"time"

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

// RunLeaseStore executes sealed, replay-safe graphs under one queue lease.
// An adapter returns nil from WithRunLease when it cannot fence checkpoints.
type RunLeaseStore interface {
	Store
	WithRunLease(kind, version string) RunLeaseStore
	RunStorage
}

// RunStorage is the fenced checkpoint boundary for a leased set of tasks.
// Fan-out batches have no edges and use the same executor as DAGs.
type RunStorage interface {
	LoadRun(context.Context, queue.Job) (RunState, error)
	CheckpointRun(context.Context, queue.Job, int64, []RunCheckpoint) error
}

type RunState struct {
	MaxParallel int
	Revision    int64
	Nodes       []RunNode
	// CheckpointOutcomes caps task attempts processed between checkpoints.
	// Zero uses 16. Dependencies may add more changed nodes to the write.
	CheckpointOutcomes int
}

type RunNode struct {
	ID      string
	Job     queue.Job
	Parents []int // positions in RunState.Nodes, in declaration order
	RunCheckpoint
}

type RunCheckpoint struct {
	JobID     string    `json:"id"`
	Status    Status    `json:"status"`
	Remaining int       `json:"remaining"`
	Result    []byte    `json:"result"`
	Error     string    `json:"error"`
	Attempts  int       `json:"attempts"`
	RetryAt   time.Time `json:"retry_at"`
}
