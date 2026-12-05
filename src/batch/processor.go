package batch

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"time"
)

var (
	ErrBusy        = errors.New("batch queue full")
	ErrResultCount = errors.New("batch handler returned wrong result count")
	ErrConfig      = errors.New("invalid batch processor configuration")
)

// Result associates one value/error with one submitted request.
type Result[R any] struct {
	Value R
	Err   error
}

type request[Q, R any] struct {
	value Q
	reply chan Result[R]
}

// Processor owns a bounded typed queue and one or more bounded batch workers.
// Each batch preserves its own request/result order and returns one
// result per input, in that order. SQL/HTTP/other business work belongs
// in the handler; a request cancellation does not undo accepted work.
type Processor[Q, R any] struct {
	ctx     context.Context
	cancel  context.CancelFunc
	queue   chan request[Q, R]
	shards  []chan request[Q, R]
	next    atomic.Uint64
	done    chan struct{}
	metrics *Metrics
}

// Outcome contains one result per request. AfterReply runs after publishing
// the results, before the processor processes another batch.
type Outcome[R any] struct {
	Results    []Result[R]
	AfterReply func()
}

const MaxWorkers = 16

type ProcessorConfig struct {
	Capacity int
	Workers  int // total consumers; parallel handlers must be concurrency-safe
	Shards   int // zero defaults to one; must not exceed Workers
	Options
}

// DefaultProcessorConfig returns the standard bounded queue and batch limits.
func DefaultProcessorConfig() ProcessorConfig {
	return ProcessorConfig{Capacity: 128, Workers: 1, Options: Options{MaxSize: 16, MaxWait: 2 * time.Millisecond}}
}

// WithDefaults fills omitted limits without changing explicit positive values.
func (cfg ProcessorConfig) WithDefaults() ProcessorConfig {
	defaults := DefaultProcessorConfig()
	if cfg.Capacity == 0 {
		cfg.Capacity = defaults.Capacity
	}
	if cfg.Workers == 0 {
		cfg.Workers = defaults.Workers
	}
	if cfg.Shards == 0 {
		cfg.Shards = 1
	}
	if cfg.MaxSize == 0 {
		cfg.MaxSize = defaults.MaxSize
	}
	if cfg.MaxWait == 0 {
		cfg.MaxWait = defaults.MaxWait
	}
	return cfg
}

// Validate checks explicit limits. Zero capacity and wait remain valid.
func (cfg ProcessorConfig) Validate() error {
	workers := cfg.Workers
	if workers == 0 {
		workers = 1
	}
	if cfg.Shards < 0 || cfg.Shards > workers || (cfg.Shards > 1 && cfg.Capacity < cfg.Shards) || cfg.Capacity < 0 || cfg.Workers < 0 || cfg.Workers > MaxWorkers || cfg.MaxSize < 1 || cfg.MaxWait < 0 {
		return ErrConfig
	}
	return nil
}

// NewProcessor starts a processor with defaults for zero-valued limits.
// It panics on invalid configuration. Use OpenProcessor for explicit limits
// or to handle configuration errors.
func NewProcessor[Q, R any](ctx context.Context, handle func(context.Context, []Q) Outcome[R], config ...ProcessorConfig) *Processor[Q, R] {
	if len(config) > 1 {
		panic(ErrConfig)
	}
	defaults := DefaultProcessorConfig()
	if len(config) == 0 {
		return newProcessor(ctx, defaults, handle)
	}
	return newProcessor(ctx, config[0].WithDefaults(), handle)
}

// New starts a processor with explicit queue and collection limits.
func New[Q, R any](ctx context.Context, capacity int, options Options, handle func(context.Context, []Q) []Result[R]) *Processor[Q, R] {
	if handle == nil {
		panic("nil batch processor handler")
	}
	return newProcessor(ctx, ProcessorConfig{Capacity: capacity, Options: options}, func(ctx context.Context, items []Q) Outcome[R] {
		return Outcome[R]{Results: handle(ctx, items)}
	})
}

func newProcessor[Q, R any](ctx context.Context, cfg ProcessorConfig, handle func(context.Context, []Q) Outcome[R]) *Processor[Q, R] {
	p, err := OpenProcessor(ctx, cfg, handle)
	if err != nil {
		panic(err)
	}
	return p
}

// OpenProcessor validates explicit limits before starting a worker.
// Zero capacity means an unbuffered queue. Zero MaxWait drains already available requests without a collection timer.
// The handler and its AfterReply hook may borrow inputs until the hook returns.
func OpenProcessor[Q, R any](ctx context.Context, cfg ProcessorConfig, handle func(context.Context, []Q) Outcome[R]) (*Processor[Q, R], error) {
	if ctx == nil || cfg.Validate() != nil || handle == nil {
		return nil, ErrConfig
	}
	ctx, cancel := context.WithCancel(ctx)
	p := &Processor[Q, R]{
		ctx: ctx, cancel: cancel, done: make(chan struct{}), metrics: cfg.Metrics,
	}
	workers := cfg.Workers
	if workers == 0 {
		workers = 1
	}
	shards := cfg.Shards
	if shards <= 1 {
		p.queue = make(chan request[Q, R], cfg.Capacity)
	} else {
		p.shards = make([]chan request[Q, R], shards)
		for i := range p.shards {
			capacity := cfg.Capacity / shards
			if i < cfg.Capacity%shards {
				capacity++
			}
			p.shards[i] = make(chan request[Q, R], capacity)
		}
	}
	var running sync.WaitGroup
	running.Add(workers)
	for i := 0; i < workers; i++ {
		queue := p.queue
		if len(p.shards) != 0 {
			queue = p.shards[i%len(p.shards)]
		}
		go func() {
			defer running.Done()
			inputs := make([]Q, 0, cfg.MaxSize)
			Run(ctx, queue, cfg.Options, func(items []request[Q, R]) {
				for _, item := range items {
					inputs = append(inputs, item.value)
				}
				outcome := handle(ctx, inputs)
				results := outcome.Results
				for i, item := range items {
					if len(results) != len(items) {
						item.reply <- Result[R]{Err: ErrResultCount}
					} else {
						item.reply <- results[i]
					}
				}
				if len(results) == len(items) && outcome.AfterReply != nil {
					outcome.AfterReply()
				}
				var zero Q
				for i := range inputs {
					inputs[i] = zero
				}
				inputs = inputs[:0]
			})
		}()
	}
	go func() {
		running.Wait()
		close(p.done)
	}()
	return p, nil
}

// Submit waits for queue space, then the result. Either context can cancel
// the wait, including when the processor has been closed.
func (p *Processor[Q, R]) Submit(ctx context.Context, value Q) (R, error) {
	return p.submit(ctx, value, nil)
}

// SubmitWhile submits and awaits a reply through a synchronous wait adapter.
func (p *Processor[Q, R]) SubmitWhile(ctx context.Context, value Q, wait func(func() error) error) (R, error) {
	if wait == nil {
		return p.Submit(ctx, value)
	}
	return withWait(func() (R, error) { return p.Submit(ctx, value) }, wait)
}

// TrySubmit returns ErrBusy immediately when the queue is full.
func (p *Processor[Q, R]) TrySubmit(ctx context.Context, value Q) (R, error) {
	return p.submit(ctx, value, func() error { return ErrBusy })
}

func (p *Processor[Q, R]) submit(ctx context.Context, value Q, busy func() error) (R, error) {
	req := request[Q, R]{value: value, reply: make(chan Result[R], 1)}
	queue := p.queue
	if len(p.shards) != 0 {
		queue = p.shards[(p.next.Add(1)-1)%uint64(len(p.shards))]
	}
	result, err := submitRequest(ctx, p.ctx, queue, req, req.reply, p.metrics, busy)
	if err != nil {
		var zero R
		return zero, err
	}
	return result.Value, result.Err
}

// Close cancels the processor. It does not close the producer queue, so
// concurrent submissions return a context error rather than panic.
func (p *Processor[Q, R]) Close() { p.cancel() }

// Done closes once the batch worker exits.
func (p *Processor[Q, R]) Done() <-chan struct{} { return p.done }
