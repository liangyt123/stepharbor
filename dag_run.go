package stepharbor

import (
	"bytes"
	"context"
	"time"

	"github.com/liangyt123/stepharbor/src/dag"
	"github.com/liangyt123/stepharbor/src/queue"
	"github.com/liangyt123/stepharbor/src/worker"
	"github.com/liangyt123/stepharbor/src/workflow"
)

func bindGraphLease[Q, R any](store dag.Store, child *workflow.Plan[dag.Task[Q, R], R], kind, version string, cfg *worker.Config) dag.Store {
	adapter, ok := store.(dag.RunLeaseStore)
	if !ok || cfg.Outbox != nil || cfg.Timeout < 0 || cfg.Timeout > 24*time.Hour {
		return store
	}
	execute, eligible := child.ReplaySafeTask()
	if !eligible {
		return store
	}
	leased := adapter.WithRunLease(kind, version)
	if leased == nil {
		return store
	}
	decode := child.RecordCodec().Unmarshal
	task := func(ctx context.Context, job queue.Job, parents []dag.Parent[[]byte]) ([]byte, error) {
		var input dag.Task[Q, R]
		if err := decode(job.Payload, &input); err != nil {
			return nil, err
		}
		input.Parents = make([]dag.Parent[R], len(parents))
		for i, parent := range parents {
			input.Parents[i].ID = parent.ID
			if err := decode(bytes.Clone(parent.Value), &input.Parents[i].Value); err != nil {
				return nil, err
			}
		}
		return execute(ctx, job, input)
	}
	if installRunWorker(cfg, kind, leased, task) {
		return leased
	}
	return store
}

func installRunWorker(cfg *worker.Config, kind string, store dag.RunStorage, task dag.RunTask) bool {
	timeout := cfg.Timeout
	if timeout == 0 {
		timeout = 20 * time.Second
	}
	policy := dag.RunPolicy{Resources: cfg.Resources, Recovery: cfg.Recovery, Concurrency: max(cfg.Concurrency, 1), Timeout: timeout, OnError: cfg.OnError}
	// A run turn admits work for up to one second, then drains current tasks
	// before handing ownership back to the existing worker.
	cfg.Timeout = timeout + 5*time.Second
	// Per-node hooks require individual attempts. Keep the run handler
	// registered as well so already admitted graphs can recover after a change.
	admit := len(cfg.Middleware) == 0 && cfg.Observe == nil && cfg.Tracer == nil && cfg.Notifier == nil
	cfg.Middleware = append(cfg.Middleware, func(next worker.Handler) worker.Handler {
		return func(ctx context.Context, job queue.Job) (queue.Transition, error) {
			if job.Kind == kind {
				return dag.ExecuteRun(ctx, store, job, policy, task)
			}
			lease, cancel := context.WithTimeout(ctx, timeout)
			defer cancel()
			return next(lease, job)
		}
	})
	return admit
}
