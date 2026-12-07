// Package dag defines independent, durable dependency graphs. Graph nodes
// execute existing workflow plans; storage adapters own atomic admission.
package dag

import "github.com/liangyt123/stepharbor/src/dag/model"

// Node declares a task and ordered, previously declared dependencies.
type Node[Q any] struct {
	ID        string
	Input     Q
	DependsOn []string
}

type Parent[R any] struct {
	ID    string
	Value R
}

// Task receives parent results in declared dependency order. GraphID is
// the caller's logical graph ID. Parent values are loaded once at entry.
type Task[Q, R any] struct {
	ID      string
	GraphID string
	Input   Q
	Parents []Parent[R]
}

type Status = model.Status

const (
	Pending   = model.Pending
	Succeeded = model.Succeeded
	Failed    = model.Failed
	Cancelled = model.Cancelled
	Blocked   = model.Blocked
)

type Limits struct {
	MaxNodes    int
	MaxParallel int
}

// Result keeps graph metadata separate from canonical queue results.
// Values contains only succeeded nodes, indexed by logical node ID.
type Result[R any] struct {
	GraphSnapshot
	Values map[string]R
}
