// Package middleware provides optional policies for durable worker execution.
package middleware

import (
	"context"
	"errors"
	"time"

	"github.com/liangyt123/stepharbor/src/queue"
	"github.com/liangyt123/stepharbor/src/recovery"
	"github.com/liangyt123/stepharbor/src/worker"
)

// Observation describes a handler attempt, not a committed transition.
type Observation struct {
	Kind     string
	Attempt  int
	Duration time.Duration
	Err      error
}

// Observe reports the inner handler's result without changing it.
func Observe(report func(Observation)) worker.Middleware {
	return func(next worker.Handler) worker.Handler {
		if report == nil {
			return next
		}
		return func(ctx context.Context, job queue.Job) (queue.Transition, error) {
			start := time.Now()
			out, err := next(ctx, job)
			report(Observation{Kind: job.Kind, Attempt: job.Attempt, Duration: time.Since(start), Err: err})
			return out, err
		}
	}
}

// Authorize checks every attempt. A denial is permanent.
func Authorize(allow func(context.Context, queue.Job) bool) worker.Middleware {
	return func(next worker.Handler) worker.Handler {
		return func(ctx context.Context, job queue.Job) (queue.Transition, error) {
			if allow == nil || !allow(ctx, job) {
				return queue.Transition{}, recovery.Permanent(errors.New("middleware: execution denied"))
			}
			return next(ctx, job)
		}
	}
}

// ErrBusy denotes transient admission pressure.
var ErrBusy = errors.New("middleware: concurrency limit reached")

// Limit shares a concurrent handler limit across all workers using the same
// instance. Excess work returns ErrBusy for durable retry; it does not block
// while holding a live permit. Retry exhaustion may fail the job.
func Limit(concurrency int) (worker.Middleware, error) {
	if concurrency < 1 {
		return nil, errors.New("middleware: concurrency must be positive")
	}
	slots := make(chan struct{}, concurrency)
	return func(next worker.Handler) worker.Handler {
		return func(ctx context.Context, job queue.Job) (queue.Transition, error) {
			if err := ctx.Err(); err != nil {
				return queue.Transition{}, err
			}
			select {
			case slots <- struct{}{}:
				defer func() { <-slots }()
			default:
				return queue.Transition{}, ErrBusy
			}
			return next(ctx, job)
		}
	}, nil
}
