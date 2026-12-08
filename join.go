package stepharbor

import (
	"errors"

	"github.com/liangyt123/stepharbor/src/orchestration"
	"github.com/liangyt123/stepharbor/src/workflow"
)

// BindTree builds a root and recursive child plan against the application's
// own join backend. The root coordinates work; the child may spawn itself.
// Both plans must have distinct names. Register before Start.
func BindTree[S, R, C, V any](a *App, build func(orchestration.SpawnBackend) (*workflow.Plan[S, R], *workflow.Plan[C, V], error)) (*Handle[S, R], error) {
	if a == nil || build == nil {
		return nil, errors.New("stepharbor: application and tree builder are required")
	}
	root, child, err := build(a.backend.join)
	if err != nil {
		return nil, err
	}
	return bindJoined(a, root, child, func(s S) S { return s })
}

// bindJoined is shared by Search and recursive workflow bindings. Only the
// child worker may write join receipts; the parent uses the base queue.
func bindJoined[Q, S, R, C, V any](a *App, parent *workflow.Plan[S, R], child *workflow.Plan[C, V], input func(Q) S) (*Handle[Q, R], error) {
	if parent == nil || child == nil || parent.Name() == child.Name() {
		return nil, errors.New("stepharbor: distinct root and child plans are required")
	}
	pc, err := a.workerConfig(WorkerInfo{Name: parent.Name(), Version: parent.Version(), Role: CoordinatorWorker}, 1)
	if err != nil {
		return nil, err
	}
	cc, err := a.workerConfig(WorkerInfo{Name: child.Name(), Version: child.Version(), Role: ChildWorker}, a.cfg.Workers)
	if err != nil {
		return nil, err
	}
	pw, err := parent.NewWorker(a.backend.base, a.backend.base, pc)
	if err != nil {
		return nil, err
	}
	cw, err := child.NewWorker(a.backend.child, a.backend.base, cc)
	if err != nil {
		return nil, err
	}
	if err := a.register(registration{registrationName(parent), pw}, registration{registrationName(child), cw}); err != nil {
		return nil, err
	}
	return newHandle(a, parent, input), nil
}
