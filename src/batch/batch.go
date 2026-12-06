// Package batch provides typed, bounded request batching without reflection.
package batch

import (
	"context"
	"sync/atomic"
	"time"
)

// Options bounds the number of requests and the time spent collecting them.
type Options struct {
	MaxSize int
	MaxWait time.Duration
	Metrics *Metrics
}

// Metrics records caller wait and serial worker service separately. Durations
// are additive within each population, not across caller and worker metrics.
type Metrics struct {
	Submitted, Replies, Cancelled       atomic.Int64
	EnqueueUS, ReplyWaitUS              atomic.Int64
	Batches, Items, CollectUS, HandleUS atomic.Int64
}

// Run collects a batch and invokes handle synchronously. The slice is
// borrowed until handle returns; copy it if retaining it. Producers must
// observe ctx cancellation, and replies must not block on departed callers.
// Closing the queue flushes its last batch; cancellation stops collection.
func Run[T any](ctx context.Context, queue <-chan T, options Options, handle func([]T)) {
	run(ctx, queue, options, handle, nil, nil)
}

// RunGrouped collects consecutive compatible items using the same bounded
// collector as Run. A group boundary retains the first item of the next
// group for the next batch. Discard receives collected but unhandled items
// on cancellation; the queue owner must drain items still in the channel.
func RunGrouped[T any](ctx context.Context, queue <-chan T, options Options, sameGroup func(T, T) bool, handle, discard func([]T)) {
	if sameGroup == nil || discard == nil {
		panic("batch: group and discard callbacks are required")
	}
	run(ctx, queue, options, handle, sameGroup, discard)
}

func run[T any](ctx context.Context, queue <-chan T, options Options, handle func([]T), sameGroup func(T, T) bool, discard func([]T)) {
	if options.MaxSize < 1 || options.MaxWait < 0 || handle == nil {
		panic("invalid batch options")
	}
	items := make([]T, 0, options.MaxSize)
	var pending T
	hasPending := false
	defer func() {
		if discard != nil {
			if len(items) > 0 {
				discard(items)
			}
			if hasPending {
				discard([]T{pending})
			}
		}
	}()
	// The module targets Go 1.20: stop and drain before resetting a timer.
	var timer *time.Timer
	defer func() {
		if timer != nil {
			timer.Stop()
		}
	}()
	for {
		var first T
		var ok bool
		if ctx.Err() != nil {
			return
		}
		if hasPending {
			first = pending
			var zero T
			pending = zero
			hasPending = false
		} else {
			select {
			case <-ctx.Done():
				return
			case first, ok = <-queue:
				if !ok {
					return
				}
			}
		}
		items = append(items[:0], first)
		var collected time.Time
		if options.Metrics != nil {
			collected = time.Now()
		}
		if options.MaxSize > 1 && options.MaxWait > 0 {
			if timer == nil {
				timer = time.NewTimer(options.MaxWait)
			} else {
				timer.Reset(options.MaxWait)
			}
		}
		closed := false
		fired := false
	collect:
		for len(items) < options.MaxSize {
			if options.MaxWait == 0 {
				select {
				case <-ctx.Done():
					return
				case next, ok := <-queue:
					if !ok {
						closed = true
						break collect
					}
					if sameGroup != nil && !sameGroup(first, next) {
						pending, hasPending = next, true
						break collect
					}
					items = append(items, next)
				default:
					break collect
				}
				continue
			}
			select {
			case <-ctx.Done():
				timer.Stop()
				return
			case <-timer.C:
				fired = true
				break collect
			case next, ok := <-queue:
				if !ok {
					closed = true
					break collect
				}
				if sameGroup != nil && !sameGroup(first, next) {
					pending, hasPending = next, true
					break collect
				}
				items = append(items, next)
			}
		}
		if timer != nil && !fired && !timer.Stop() {
			// This goroutine is the sole receiver. A failed Stop means
			// the expiration must be consumed before the next Reset.
			<-timer.C
		}
		if ctx.Err() != nil {
			return
		}
		if m := options.Metrics; m != nil {
			m.CollectUS.Add(time.Since(collected).Microseconds())
			m.Batches.Add(1)
			m.Items.Add(int64(len(items)))
			start := time.Now()
			handle(items)
			m.HandleUS.Add(time.Since(start).Microseconds())
		} else {
			handle(items)
		}
		var zero T
		for i := range items {
			items[i] = zero
		}
		items = items[:0]
		if closed {
			return
		}
	}
}

// Call submits a typed request, waiting for queue space and a buffered reply.
// Cancellation stops waiting, not an operation that already entered the queue.
func Call[T, R any](ctx context.Context, queue chan<- T, request T, reply <-chan R) (R, error) {
	return CallMeasured(ctx, queue, request, reply, nil)
}

// CallMeasured separates queue admission from the subsequent reply wait.
// Reply wait includes queue residence, aggregation, handling and wakeup.
func CallMeasured[T, R any](ctx context.Context, queue chan<- T, request T, reply <-chan R, m *Metrics) (R, error) {
	return submitRequest(ctx, nil, queue, request, reply, m, nil)
}

func submitRequest[T, R any](ctx, service context.Context, queue chan<- T, request T, reply <-chan R, m *Metrics, busy func() error) (R, error) {
	var zero R
	var start time.Time
	var stop <-chan struct{}
	if service != nil {
		stop = service.Done()
	}
	if m != nil {
		start = time.Now()
	}
	err := ctx.Err()
	if err == nil && service != nil {
		err = service.Err()
	}
	if err == nil {
		if busy == nil {
			select {
			case <-stop:
				err = service.Err()
			case <-ctx.Done():
				err = ctx.Err()
			case queue <- request:
			}
		} else {
			select {
			case <-stop:
				err = service.Err()
			case <-ctx.Done():
				err = ctx.Err()
			case queue <- request:
			default:
				err = busy()
				if m != nil {
					m.EnqueueUS.Add(time.Since(start).Microseconds())
				}
				return zero, err
			}
		}
	}
	if m != nil {
		m.EnqueueUS.Add(time.Since(start).Microseconds())
	}
	if err != nil {
		if m != nil {
			m.Cancelled.Add(1)
		}
		return zero, err
	}
	if m != nil {
		m.Submitted.Add(1)
		start = time.Now()
		defer func() { m.ReplyWaitUS.Add(time.Since(start).Microseconds()) }()
	}
	select {
	case <-stop:
		err = service.Err()
	case <-ctx.Done():
		err = ctx.Err()
	case result := <-reply:
		if m != nil {
			m.Replies.Add(1)
		}
		return result, nil
	}
	if m != nil {
		m.Cancelled.Add(1)
	}
	return zero, err
}

// CallWithWait runs a measured call through a synchronous wait adapter.
// The adapter can release a resource before invoking the call and reacquire
// it before returning. A nil adapter performs the call directly.
func CallWithWait[T, R any](ctx context.Context, queue chan<- T, request T, reply <-chan R, m *Metrics, wait func(func() error) error) (R, error) {
	return withWait(func() (R, error) { return CallMeasured(ctx, queue, request, reply, m) }, wait)
}

func withWait[R any](call func() (R, error), wait func(func() error) error) (R, error) {
	if wait == nil {
		return call()
	}
	var result R
	err := wait(func() error {
		var err error
		result, err = call()
		return err
	})
	return result, err
}

// TryCall rejects a full queue rather than waiting for admission. Both the
// caller and service contexts control the wait; busy supplies the domain error.
func TryCall[T, R any](ctx, service context.Context, queue chan<- T, request T, reply <-chan R, busy func() error) (R, error) {
	if busy == nil {
		busy = func() error { return ErrBusy }
	}
	return submitRequest(ctx, service, queue, request, reply, nil, busy)
}
