// Package engine composes workflows, operations and background services under
// one resource coordinator and one managed process lifecycle.
package engine

import (
	"context"
	"errors"
	"fmt"
	"sync"

	"stepharbor/src/httpkit"
	"stepharbor/src/lifecycle"
	"stepharbor/src/operation"
	"stepharbor/src/queue"
	"stepharbor/src/scheduler"
	"stepharbor/src/worker"
	"stepharbor/src/workflow"
)

type Config struct {
	Resources scheduler.ResourceConfig
}

type Option func(*Engine) error

type Engine struct {
	mu        sync.Mutex
	started   bool
	configErr error
	resources *scheduler.Resources
	services  lifecycle.Group
	clients   uint64
}

func New(cfg Config) *Engine {
	return &Engine{resources: scheduler.NewResources(cfg.Resources)}
}

func (e *Engine) Resources() *scheduler.Resources { return e.resources }

// NewJSONClient creates a bounded HTTP client that shares Engine network
// permits and closes its idle connections during Engine shutdown. Call before Run.
func (e *Engine) NewJSONClient(config httpkit.JSONConfig) (*httpkit.JSONClient, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.started {
		return nil, errors.New("engine: cannot add HTTP client after Run")
	}
	if e.configErr != nil {
		return nil, e.configErr
	}
	config.Resources = e.resources
	client, err := httpkit.NewJSONClient(config)
	if err != nil {
		return nil, err
	}
	e.clients++
	name := fmt.Sprintf("http-json-%d", e.clients)
	err = e.services.Add(name, func(context.Context) (lifecycle.Runner, func(), error) {
		return func(ctx context.Context) error { <-ctx.Done(); return nil }, client.Close, nil
	})
	if err != nil {
		client.Close()
		return nil, err
	}
	return client, nil
}

// Use registers runtime components before Run. Options are applied once and
// in order; every service is started by Run and closed in reverse order.
func (e *Engine) Use(options ...Option) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.started {
		return errors.New("engine: registration after Run")
	}
	if e.configErr != nil {
		return e.configErr
	}
	for _, option := range options {
		if option == nil {
			e.configErr = errors.New("engine: nil option")
			return e.configErr
		}
		if err := option(e); err != nil {
			e.configErr = err
			return e.configErr
		}
	}
	return nil
}

func (e *Engine) Run(ctx context.Context) error {
	e.mu.Lock()
	if e.started {
		e.mu.Unlock()
		return errors.New("engine: Run may only be called once")
	}
	if e.configErr != nil {
		e.mu.Unlock()
		return e.configErr
	}
	e.started = true
	e.mu.Unlock()
	return e.services.Run(ctx)
}

func WithComponent(name string, component lifecycle.Component) Option {
	return func(e *Engine) error { return e.services.Add(name, component) }
}

func WithManaged(name string, component lifecycle.Managed) Option {
	return WithComponent(name, lifecycle.Manage(component))
}

func WithOperation[Q, R any](name string, op *operation.Operation[Q, R]) Option {
	if op == nil {
		return func(*Engine) error { return errors.New("engine: operation is required") }
	}
	return WithManaged(name, op)
}

func WithService(name string, run func(context.Context), close func()) Option {
	return func(e *Engine) error { return e.services.AddService(name, run, close) }
}

func WithWorker(name string, worker *worker.Worker) Option {
	if worker == nil {
		return func(*Engine) error { return errors.New("engine: worker is required") }
	}
	return WithService(name, func(ctx context.Context) { worker.Run(ctx) }, nil)
}

// WithWorkflow constructs the worker during Engine startup and injects the
// shared resource coordinator into its runtime configuration.
func WithWorkflow[S, R any](name string, plan *workflow.Plan[S, R], store queue.Store, events queue.Events, config worker.Config) Option {
	return func(e *Engine) error {
		if plan == nil {
			return errors.New("engine: workflow plan is required")
		}
		return e.services.Add(name, func(context.Context) (lifecycle.Runner, func(), error) {
			config.Resources = e.resources
			worker, err := plan.NewWorker(store, events, config)
			if err != nil {
				return nil, nil, err
			}
			return func(ctx context.Context) error { worker.Run(ctx); return nil }, nil, nil
		})
	}
}
