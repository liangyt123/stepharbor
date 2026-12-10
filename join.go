package stepharbor

import (
	"context"
	"errors"
	"time"

	"github.com/liangyt123/stepharbor/src/dag"
	"github.com/liangyt123/stepharbor/src/orchestration"
	"github.com/liangyt123/stepharbor/src/queue"
	"github.com/liangyt123/stepharbor/src/search"
	"github.com/liangyt123/stepharbor/src/worker"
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

// Recursive plans keep ordinary child admission.
func bindJoined[Q, S, R, C, V any](a *App, parent *workflow.Plan[S, R], child *workflow.Plan[C, V], input func(Q) S) (*Handle[Q, R], error) {
	if parent == nil || child == nil || parent.Name() == child.Name() {
		return nil, errors.New("stepharbor: distinct root and child plans are required")
	}
	cc, err := a.workerConfig(WorkerInfo{Name: child.Name(), Version: child.Version(), Role: ChildWorker}, a.cfg.Workers)
	if err != nil {
		return nil, err
	}
	bindBatchLease(a.backend.join, child, &cc)
	return registerJoined(a, parent, child, cc, input)
}

func registerJoined[Q, S, R, C, V any](a *App, parent *workflow.Plan[S, R], child *workflow.Plan[C, V], cc worker.Config, input func(Q) S) (*Handle[Q, R], error) {
	pc, err := a.workerConfig(WorkerInfo{Name: parent.Name(), Version: parent.Version(), Role: CoordinatorWorker}, 1)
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

func bindSearchPlan[S, C, R any](a *App, name, version string, limits search.Limits, strategy search.Strategy[S, C, R], child *workflow.Plan[C, R], options ...search.Option) (*Handle[S, search.State[S, C]], error) {
	if child == nil {
		return nil, errors.New("stepharbor: search child plan is required")
	}
	cfg, err := a.workerConfig(WorkerInfo{Name: child.Name(), Version: child.Version(), Role: ChildWorker}, a.cfg.Workers)
	if err != nil {
		return nil, err
	}
	backend := bindBatchLease(a.backend.join, child, &cfg)
	parent, err := search.Build(name, version, limits, strategy, child, backend, options...)
	if err != nil {
		return nil, err
	}
	return registerJoined(a, parent, child, cfg, func(s S) search.State[S, C] { return search.State[S, C]{Data: s} })
}

func bindBatchLease[C, R any](backend orchestration.SpawnBackend, child *workflow.Plan[C, R], cfg *worker.Config) orchestration.SpawnBackend {
	adapter, ok := backend.(orchestration.BatchLeaseBackend)
	if !ok || cfg.Outbox != nil || cfg.Timeout < 0 || cfg.Timeout > 24*time.Hour {
		return backend
	}
	execute, eligible := child.ReplaySafeTask()
	if !eligible {
		return backend
	}
	kind := child.Kind("~join-run")
	leased := adapter.WithBatchLease(kind, child.Version())
	if leased == nil {
		return backend
	}
	decode := child.RecordCodec().Unmarshal
	task := func(ctx context.Context, job queue.Job, _ []dag.Parent[[]byte]) ([]byte, error) {
		var input C
		if err := decode(job.Payload, &input); err != nil {
			return nil, err
		}
		return execute(ctx, job, input)
	}
	if installRunWorker(cfg, kind, leased, task) {
		return leased
	}
	return backend
}
