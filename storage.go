package stepharbor

import (
	"context"
	"errors"
	"github.com/liangyt123/stepharbor/src/dag"
	"github.com/liangyt123/stepharbor/src/orchestration"
	"github.com/liangyt123/stepharbor/src/queue"
)

// Storage describes one transaction domain. Its zero value is invalid.
type Storage struct {
	open func(context.Context) (backend, error)
}

// DurableStore is the base persistence contract required by typed handles.
// Implementations must preserve fenced updates and atomic transactions.
type DurableStore interface {
	queue.Store
	queue.Events
	queue.ResultReader
	queue.JobInspector
	queue.RecoveryStore
	queue.TaskCanceller
}

type backend struct {
	base  DurableStore
	child queue.Store
	join  orchestration.SpawnBackend
	tree  orchestration.TreeLifecycle
	graph func(context.Context) (dag.Store, error)
	close func() error
}

// StorageAdapter supplies one initialized transaction domain. Base and Child
// must share atomic spawn, event and receipt semantics with Join and Tree.
// Close is optional; when supplied, ownership transfers to the application.
type StorageAdapter struct {
	Base  DurableStore
	Child queue.Store
	Join  orchestration.SpawnBackend
	Tree  orchestration.TreeLifecycle
	// Graph is optional. It must share the Base transaction domain.
	Graph     dag.Store
	OpenGraph func(context.Context) (dag.Store, error)
	Close     func() error
}

// CustomStorage opens a third-party adapter through the same runtime used by
// built-in backends. The opener must clean up on error. Interface presence
// alone does not prove durability: adapters must pass backend contract tests.
func CustomStorage(open func(context.Context) (StorageAdapter, error)) Storage {
	return Storage{open: func(ctx context.Context) (backend, error) {
		if open == nil {
			return backend{}, errors.New("stepharbor: storage opener is required")
		}
		adapter, err := open(ctx)
		if err != nil {
			return backend{}, err
		}
		if adapter.Base == nil || adapter.Child == nil || adapter.Join == nil || adapter.Tree == nil {
			err := errors.New("stepharbor: storage requires base, child, join and tree capabilities")
			if adapter.Close != nil {
				err = errors.Join(err, adapter.Close())
			}
			return backend{}, err
		}
		b := backend{base: adapter.Base, child: adapter.Child, join: adapter.Join, tree: adapter.Tree, close: adapter.Close}
		if adapter.Graph != nil && adapter.OpenGraph != nil {
			err := errors.New("stepharbor: choose Graph or OpenGraph, not both")
			if adapter.Close != nil {
				err = errors.Join(err, adapter.Close())
			}
			return backend{}, err
		}
		b.graph = adapter.OpenGraph
		if adapter.Graph != nil {
			b.graph = func(context.Context) (dag.Store, error) { return adapter.Graph, nil }
		}
		return b, nil
	}}
}
