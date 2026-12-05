// Package operation binds typed handlers to timeout, batching and observation policy.
package operation

import (
	"context"
	"errors"
	"sync"
	"time"

	"stepharbor/src/batch"
	"stepharbor/src/resource"
	"stepharbor/src/scheduler"
	"stepharbor/src/tracing"
)

var (
	ErrAlreadyStarted = errors.New("operation: already started")
	ErrNotStarted     = errors.New("operation: not started")
	ErrClosed         = errors.New("operation: closed")
)

type Handler[Q, R any] func(context.Context, Q) (R, error)
type BatchHandler[Q, R any] func(context.Context, []Q) []batch.Result[R]
type ResourcePolicy func(context.Context, func(context.Context) error) error

type Observation struct {
	Name     string
	Duration time.Duration
	Err      error
}

type Config[Q, R any] struct {
	Name       string
	Timeout    time.Duration
	Batch      *batch.ProcessorConfig
	Memory     *resource.Budget
	MemorySize func(Q) int64
	Resource   ResourcePolicy
	Tracer     tracing.Tracer
	Observe    func(Observation)
	Handle     Handler[Q, R]
	HandleMany BatchHandler[Q, R]
}

type Operation[Q, R any] struct {
	cfg       Config[Q, R]
	mu        sync.Mutex
	started   bool
	closed    bool
	processor *batch.Processor[Q, R]
}

func New[Q, R any](cfg Config[Q, R]) (*Operation[Q, R], error) {
	if cfg.Name == "" || cfg.Timeout < 0 || (cfg.Handle == nil && (cfg.Batch == nil || cfg.HandleMany == nil)) || (cfg.Batch == nil) != (cfg.HandleMany == nil) || (cfg.Memory == nil) != (cfg.MemorySize == nil) {
		return nil, errors.New("operation: name and handler are required; batching needs config and batch handler")
	}
	if cfg.Batch != nil {
		if err := cfg.Batch.Validate(); err != nil {
			return nil, err
		}
	}
	return &Operation[Q, R]{cfg: cfg}, nil
}

// Start opens the optional bounded batch processor. An operation is single-use.
func (o *Operation[Q, R]) Start(ctx context.Context) error {
	if ctx == nil {
		return errors.New("operation: context is required")
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.started || o.closed {
		return ErrAlreadyStarted
	}
	o.started = true
	if o.cfg.Batch == nil {
		return nil
	}
	p, err := batch.OpenProcessor(ctx, *o.cfg.Batch, func(batchCtx context.Context, items []Q) batch.Outcome[R] {
		started := time.Now()
		callCtx, cancel := o.callContext(batchCtx)
		defer cancel()
		callCtx, endSpan := tracing.Start(callCtx, o.cfg.Tracer, "operation/"+o.cfg.Name)
		release, err := o.acquireMemory(callCtx, items)
		if err != nil {
			endSpan(err)
			results := make([]batch.Result[R], len(items))
			for i := range results {
				results[i].Err = err
			}
			if o.cfg.Observe != nil {
				elapsed := time.Since(started)
				for range results {
					o.cfg.Observe(Observation{Name: o.cfg.Name, Duration: elapsed, Err: err})
				}
			}
			return batch.Outcome[R]{Results: results}
		}
		defer release()
		var results []batch.Result[R]
		err = o.runResource(callCtx, func(resourceCtx context.Context) error {
			results = o.cfg.HandleMany(resourceCtx, items)
			return nil
		})
		spanErr := err
		if err != nil {
			results = make([]batch.Result[R], len(items))
			for i := range results {
				results[i].Err = err
			}
		}
		endSpan(spanErr)
		if o.cfg.Observe != nil {
			elapsed := time.Since(started)
			for _, result := range results {
				o.cfg.Observe(Observation{Name: o.cfg.Name, Duration: elapsed, Err: result.Err})
			}
		}
		return batch.Outcome[R]{Results: results}
	})
	if err != nil {
		o.started = false
		return err
	}
	o.processor = p
	return nil
}

func (o *Operation[Q, R]) Execute(ctx context.Context, input Q) (R, error) {
	if ctx == nil {
		var zero R
		return zero, errors.New("operation: context is required")
	}
	if err := o.state(); err != nil {
		var zero R
		return zero, err
	}
	if o.processor != nil {
		return o.processor.Submit(ctx, input)
	}
	return o.execute(ctx, input)
}

func (o *Operation[Q, R]) TryExecute(ctx context.Context, input Q) (R, error) {
	if ctx == nil {
		var zero R
		return zero, errors.New("operation: context is required")
	}
	if err := o.state(); err != nil {
		var zero R
		return zero, err
	}
	if o.processor != nil {
		return o.processor.TrySubmit(ctx, input)
	}
	return o.execute(ctx, input)
}

func (o *Operation[Q, R]) execute(ctx context.Context, input Q) (R, error) {
	started := time.Now()
	callCtx, cancel := o.callContext(ctx)
	defer cancel()
	callCtx, endSpan := tracing.Start(callCtx, o.cfg.Tracer, "operation/"+o.cfg.Name)
	release, err := o.acquireMemory(callCtx, []Q{input})
	if err != nil {
		endSpan(err)
		var zero R
		return zero, err
	}
	defer release()
	var result R
	err = o.runResource(callCtx, func(resourceCtx context.Context) error {
		var runErr error
		result, runErr = o.cfg.Handle(resourceCtx, input)
		return runErr
	})
	endSpan(err)
	if o.cfg.Observe != nil {
		o.cfg.Observe(Observation{Name: o.cfg.Name, Duration: time.Since(started), Err: err})
	}
	return result, err
}

func (o *Operation[Q, R]) runResource(ctx context.Context, run func(context.Context) error) error {
	if o.cfg.Resource == nil {
		return run(ctx)
	}
	return o.cfg.Resource(ctx, run)
}

// NetworkPolicy applies the scheduler's bounded network and optional lane policy.
func NetworkPolicy(resources *scheduler.Resources, lanes *scheduler.Lanes[string], key string) ResourcePolicy {
	return func(ctx context.Context, run func(context.Context) error) error {
		if resources == nil {
			return run(ctx)
		}
		return resources.NetworkStage(ctx, lanes, key, func() error { return run(ctx) })
	}
}

// ComputePolicy applies the configured CPU policy around an operation.
func ComputePolicy(resources *scheduler.Resources) ResourcePolicy {
	return func(ctx context.Context, run func(context.Context) error) error {
		if resources == nil {
			return run(ctx)
		}
		var runErr error
		if err := resources.Compute(ctx, func() { runErr = run(ctx) }); err != nil {
			return err
		}
		return runErr
	}
}

// DatabasePolicy uses the database permit attached to an active scheduler scope.
func DatabasePolicy() ResourcePolicy {
	return func(ctx context.Context, run func(context.Context) error) error {
		if scope := scheduler.ScopeFrom(ctx); scope != nil {
			return scope.Database(ctx, func() error { return run(ctx) })
		}
		return run(ctx)
	}
}

func (o *Operation[Q, R]) acquireMemory(ctx context.Context, inputs []Q) (func(), error) {
	if o.cfg.Memory == nil {
		return func() {}, nil
	}
	const maxInt64 = int64(^uint64(0) >> 1)
	var amount int64
	for _, input := range inputs {
		n := o.cfg.MemorySize(input)
		if n < 0 || amount > maxInt64-n {
			return nil, errors.New("operation: invalid memory estimate")
		}
		amount += n
	}
	return o.cfg.Memory.Acquire(ctx, amount)
}

func (o *Operation[Q, R]) callContext(ctx context.Context) (context.Context, context.CancelFunc) {
	if o.cfg.Timeout > 0 {
		return context.WithTimeout(ctx, o.cfg.Timeout)
	}
	return context.WithCancel(ctx)
}

func (o *Operation[Q, R]) state() error {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.closed {
		return ErrClosed
	}
	if !o.started {
		return ErrNotStarted
	}
	return nil
}

// Close stops the batch processor and waits for its workers to join.
func (o *Operation[Q, R]) Close() {
	o.mu.Lock()
	if o.closed {
		o.mu.Unlock()
		return
	}
	o.closed = true
	p := o.processor
	o.mu.Unlock()
	if p != nil {
		batch.CloseAndWait(p)
	}
}
