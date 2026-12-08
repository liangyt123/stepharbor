// Package operation binds typed handlers to timeout, batching and observation policy.
package operation

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/liangyt123/stepharbor/src/batch"
	"github.com/liangyt123/stepharbor/src/resource"
	"github.com/liangyt123/stepharbor/src/scheduler"
	"github.com/liangyt123/stepharbor/src/tracing"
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
		batchConfig := *cfg.Batch
		cfg.Batch = &batchConfig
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
		return o.executeBatch(batchCtx, items)
	})
	if err != nil {
		o.started = false
		return err
	}
	o.processor = p
	return nil
}

func (o *Operation[Q, R]) Execute(ctx context.Context, input Q) (R, error) {
	return o.submit(ctx, input, false)
}

func (o *Operation[Q, R]) TryExecute(ctx context.Context, input Q) (R, error) {
	return o.submit(ctx, input, true)
}

func (o *Operation[Q, R]) submit(ctx context.Context, input Q, nonblocking bool) (R, error) {
	var zero R
	if ctx == nil {
		return zero, errors.New("operation: context is required")
	}
	if err := o.state(); err != nil {
		return zero, err
	}
	if o.processor != nil {
		if nonblocking {
			return o.processor.TrySubmit(ctx, input)
		}
		return o.processor.Submit(ctx, input)
	}
	return o.execute(ctx, input)
}

func (o *Operation[Q, R]) executeBatch(ctx context.Context, items []Q) batch.Outcome[R] {
	started := time.Now()
	var results []batch.Result[R]
	err := o.invoke(ctx, items, func(callCtx context.Context) error {
		results = o.cfg.HandleMany(callCtx, items)
		return nil
	})
	if err != nil {
		results = make([]batch.Result[R], len(items))
		for i := range results {
			results[i].Err = err
		}
	}
	if o.cfg.Observe != nil {
		elapsed := time.Since(started)
		for _, result := range results {
			o.cfg.Observe(Observation{Name: o.cfg.Name, Duration: elapsed, Err: result.Err})
		}
	}
	return batch.Outcome[R]{Results: results}
}

func (o *Operation[Q, R]) execute(ctx context.Context, input Q) (R, error) {
	started := time.Now()
	var result R
	err := o.invoke(ctx, []Q{input}, func(callCtx context.Context) error {
		var runErr error
		result, runErr = o.cfg.Handle(callCtx, input)
		return runErr
	})
	if o.cfg.Observe != nil {
		o.cfg.Observe(Observation{Name: o.cfg.Name, Duration: time.Since(started), Err: err})
	}
	return result, err
}

// invoke owns common timeout, tracing, memory admission and resource policy.
func (o *Operation[Q, R]) invoke(ctx context.Context, inputs []Q, run func(context.Context) error) error {
	callCtx, cancel := o.callContext(ctx)
	defer cancel()
	callCtx, endSpan := tracing.Start(callCtx, o.cfg.Tracer, "operation/"+o.cfg.Name)
	release, err := o.acquireMemory(callCtx, inputs)
	if err != nil {
		endSpan(err)
		return err
	}
	defer release()
	err = o.runResource(callCtx, run)
	endSpan(err)
	return err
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

// DatabasePolicy parks an active worker scope before acquiring its
// database permit. Outside a scope it uses the supplied shared pool.
// A nil pool permits direct execution only when no scope is attached.
func DatabasePolicy(resources *scheduler.Resources) ResourcePolicy {
	return func(ctx context.Context, run func(context.Context) error) error {
		call := func() error { return run(ctx) }
		if scope := scheduler.ScopeFrom(ctx); scope != nil {
			return scope.Database(ctx, call)
		}
		return resources.Database(ctx, call)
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

// Policy captures the optional timeout and observation callback once.
// Other operation settings can use the same typed configuration callback.
func Policy[Q, R any](timeout time.Duration, observe func(Observation)) func(*Config[Q, R]) {
	return func(cfg *Config[Q, R]) { cfg.Timeout = timeout; cfg.Observe = observe }
}
