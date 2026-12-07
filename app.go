// Package stepharbor provides a typed application entry point over the
// existing Engine, durable workflow plans and queue adapters.
package stepharbor

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/liangyt123/stepharbor/src/engine"
	"github.com/liangyt123/stepharbor/src/lifecycle"
	"github.com/liangyt123/stepharbor/src/scheduler"
	"github.com/liangyt123/stepharbor/src/worker"
)

var ErrNotRunning = errors.New("stepharbor: application is not running")

// Config controls application assembly. Worker concurrency is per registered
// plan, not a global concurrency limit; use Resources for shared permits.
type Config struct {
	Storage     Storage
	Workers     int
	Performance worker.PerformanceProfile
	Resources   scheduler.ResourceConfig
	OnError     func(error)
	// ShutdownTimeout bounds the default drain phase. Zero uses 30 seconds.
	ShutdownTimeout time.Duration
	// ConfigureWorker customizes execution policy per registered plan. It runs
	// during binding, before workers start. The shared runtime owns the store,
	// handler, identity and resource controller; the callback must not replace them.
	ConfigureWorker func(WorkerInfo, *worker.Config) error
	// Middleware wraps all bound plans, outside plan-specific middleware.
	Middleware []worker.Middleware
}

// App owns one Engine lifecycle. Bind plans before Start; Close is idempotent
// and joins workers and in-flight handle calls before releasing owned storage.
type App struct {
	mu                     sync.Mutex
	cfg                    Config
	backend                backend
	engine                 *engine.Engine
	registered             map[string]bool
	started, closed        bool
	draining               bool
	drain                  chan struct{}
	workerDone             []<-chan struct{}
	ingressDone            []<-chan struct{}
	dependencyDone         []<-chan struct{}
	ingressDrain           chan struct{}
	dependencyDrain        chan struct{}
	shutdownOnce           sync.Once
	shutdownErr            error
	ctx                    context.Context
	cancel                 context.CancelFunc
	ready, done, closeDone chan struct{}
	ops                    sync.WaitGroup
	runErr, closeErr       error
}

// Open initializes storage but does not start workers. ctx bounds setup only.
func Open(ctx context.Context, cfg Config) (*App, error) {
	if ctx == nil || cfg.Storage.open == nil || cfg.Workers < 0 || cfg.Workers > 1000 || cfg.ShutdownTimeout < 0 {
		return nil, errors.New("stepharbor: invalid application configuration")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if cfg.ShutdownTimeout == 0 {
		cfg.ShutdownTimeout = 30 * time.Second
	}
	if cfg.Workers == 0 {
		cfg.Workers = 4
	}
	for _, m := range cfg.Middleware {
		if m == nil {
			return nil, errors.New("stepharbor: nil application middleware")
		}
	}
	cfg.Middleware = append([]worker.Middleware(nil), cfg.Middleware...)
	b, err := cfg.Storage.open(ctx)
	if err != nil {
		return nil, err
	}
	return &App{
		cfg:             cfg,
		backend:         b,
		engine:          engine.New(engine.Config{Resources: cfg.Resources}),
		registered:      make(map[string]bool),
		ready:           make(chan struct{}),
		done:            make(chan struct{}),
		closeDone:       make(chan struct{}),
		drain:           make(chan struct{}),
		ingressDrain:    make(chan struct{}),
		dependencyDrain: make(chan struct{}),
	}, nil
}

type registration struct {
	name   string
	worker *worker.Worker
}

// Use registers lifecycle components before Start. Components open before
// workers execute, close in reverse order, and propagate runner errors.
// Names are isolated from internal worker registrations.
func (a *App) Use(name string, component lifecycle.Component) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.started || a.closed || name == "" || component == nil {
		return errors.New("stepharbor: valid component required before Start")
	}
	key := "extension:" + name
	if a.registered[key] {
		return fmt.Errorf("stepharbor: duplicate component %q", name)
	}
	if err := a.engine.Use(engine.WithComponent(key, component)); err != nil {
		return err
	}
	a.registered[key] = true
	return nil
}

// Manage registers a lifecycle-aware operation or service before Start.
func (a *App) Manage(name string, component lifecycle.Managed) error {
	if component == nil {
		return errors.New("stepharbor: managed component is required")
	}
	return a.Use(name, lifecycle.Manage(component))
}

func (a *App) register(items ...registration) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.started || a.closed {
		return errors.New("stepharbor: bind before Start")
	}
	seen := make(map[string]bool, len(items))
	opts := make([]engine.Option, 0, len(items))
	done := make([]<-chan struct{}, 0, len(items))
	for _, item := range items {
		if a.registered[item.name] || seen[item.name] {
			return fmt.Errorf("stepharbor: duplicate workflow %q", item.name)
		}
		seen[item.name] = true
		stopped := make(chan struct{})
		done = append(done, stopped)
		opts = append(opts, engine.WithService(item.name, func(ctx context.Context) {
			defer close(stopped)
			item.worker.RunDraining(ctx, a.drain)
		}, nil))
	}
	if err := a.engine.Use(opts...); err != nil {
		return err
	}
	a.workerDone = append(a.workerDone, done...)
	for name := range seen {
		a.registered[name] = true
	}
	return nil
}

// WorkerInfo identifies the plan and its role when choosing execution policy.
type WorkerInfo struct {
	Name, Version string
	Role          WorkerRole
}

type WorkerRole string

const (
	StandaloneWorker  WorkerRole = "standalone"
	CoordinatorWorker WorkerRole = "coordinator"
	ChildWorker       WorkerRole = "child"
)

func (a *App) workerConfig(info WorkerInfo, n int) (worker.Config, error) {
	cfg := worker.Config{Concurrency: n, Performance: a.cfg.Performance, OnError: a.cfg.OnError}
	if a.cfg.ConfigureWorker != nil {
		if err := a.cfg.ConfigureWorker(info, &cfg); err != nil {
			return worker.Config{}, fmt.Errorf("stepharbor: configure %s: %w", info.Name, err)
		}
	}
	if cfg.Store != nil || cfg.Handler != nil || cfg.LocalHandler != nil || cfg.Resources != nil || cfg.Kind != "" || cfg.Version != "" {
		return worker.Config{}, errors.New("stepharbor: worker identity, storage, handlers and resources are runtime-owned")
	}
	if len(a.cfg.Middleware) != 0 {
		cfg.Middleware = append(append([]worker.Middleware(nil), a.cfg.Middleware...), cfg.Middleware...)
	}
	cfg.Resources = a.engine.Resources()
	return cfg, nil
}

// Start launches the registered workers through Engine. It returns after
// lifecycle startup, not after any particular job is claimed. ctx controls
// the running lifetime; cancellation requests graceful shutdown. Start may only succeed once.
func (a *App) Start(ctx context.Context) error {
	if ctx == nil {
		return errors.New("stepharbor: context is required")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	a.mu.Lock()
	if a.started || a.closed || len(a.registered) == 0 {
		a.mu.Unlock()
		return errors.New("stepharbor: Start requires a fresh application with registered components")
	}
	if err := a.engine.Use(engine.WithService("tree-cancellation-recovery", func(ctx context.Context) { a.backend.tree.RunTreeRecovery(ctx, a.cfg.OnError) }, nil), engine.WithService("application-ready", func(ctx context.Context) { close(a.ready); <-ctx.Done() }, nil)); err != nil {
		a.mu.Unlock()
		return err
	}
	a.ctx, a.cancel = context.WithCancel(context.WithoutCancel(ctx))
	a.started = true
	go func() {
		defer close(a.done)
		defer a.cancel()
		a.runErr = a.engine.Run(a.ctx)
	}()
	a.mu.Unlock()
	go func() {
		select {
		case <-ctx.Done():
			if err := a.Close(); err != nil && a.cfg.OnError != nil {
				a.cfg.OnError(err)
			}
		case <-a.done:
		}
	}()
	select {
	case <-a.ready:
		return errors.Join(ctx.Err(), a.ctx.Err())
	case <-a.done:
		if a.runErr != nil {
			return a.runErr
		}
		return ErrNotRunning
	case <-ctx.Done():
		// Startup may be blocked inside a component opener. Cancel it
		// immediately rather than waiting for workers that never started.
		return errors.Join(ctx.Err(), a.Abort())
	}
}

// begin prevents storage shutdown during a handle call and cancels local
// waiting on application shutdown. It never cancels a persisted job.
func (a *App) begin(ctx context.Context) (context.Context, func(), error) {
	return a.beginOperation(ctx, false)
}

func (a *App) beginOperation(ctx context.Context, callback bool) (context.Context, func(), error) {
	if ctx == nil {
		return nil, nil, errors.New("stepharbor: context is required")
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.started || a.closed || (a.draining && !callback) || a.ctx.Err() != nil {
		return nil, nil, ErrNotRunning
	}
	select {
	case <-a.ready:
	default:
		return nil, nil, ErrNotRunning
	}
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	a.ops.Add(1)
	op, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(a.ctx, cancel)
	return op, func() { stop(); cancel(); a.ops.Done() }, nil
}

// Close is the default graceful shutdown path. The configured timeout
// bounds draining, not the time an uncooperative handler takes to exit.
func (a *App) Close() error {
	ctx, cancel := context.WithTimeout(context.Background(), a.cfg.ShutdownTimeout)
	defer cancel()
	return a.Shutdown(ctx)
}

// Shutdown rejects new handle calls and stops claiming work. Claimed
// handlers, persistence, renewals and managed dependencies remain alive
// until the workers have drained. Unclaimed jobs and durable waits survive.
// Expiry escalates to Abort; all goroutines still join before storage closes.
func (a *App) Shutdown(ctx context.Context) error {
	if ctx == nil {
		return errors.New("stepharbor: shutdown context is required")
	}
	// Serialize phase transitions; a concurrent caller with a shorter
	// deadline can still escalate via Abort.
	finished := make(chan struct{})
	go func() {
		a.shutdownOnce.Do(func() { a.shutdownErr = a.drainAndClose(ctx) })
		close(finished)
	}()
	select {
	case <-finished:
		return a.shutdownErr
	case <-ctx.Done():
		err := a.Abort()
		<-finished
		return errors.Join(ctx.Err(), err, a.shutdownErr)
	}
}

// Abort cancels the execution context immediately, joins workers and handle
// calls, then closes owned storage. It is the explicit force-stop path.
func (a *App) Abort() error {
	a.mu.Lock()
	if a.closed {
		a.mu.Unlock()
		<-a.closeDone
		return a.closeErr
	}
	a.closed = true
	started := a.started
	if started {
		a.cancel()
	}
	a.mu.Unlock()
	if started {
		<-a.done
	}
	a.ops.Wait()
	var storageErr error
	if a.backend.close != nil {
		storageErr = a.backend.close()
	}
	a.closeErr = errors.Join(a.runErr, storageErr)
	close(a.closeDone)
	return a.closeErr
}

// Wait joins the running application and its cleanup.
func (a *App) Wait() error {
	a.mu.Lock()
	started := a.started
	a.mu.Unlock()
	if !started {
		return ErrNotRunning
	}
	select {
	case <-a.closeDone:
		return a.closeErr
	case <-a.done:
		return a.Abort()
	}
}
