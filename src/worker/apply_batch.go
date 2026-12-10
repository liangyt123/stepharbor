package worker

import (
	"context"
	"errors"
	"sync/atomic"
	"time"

	"github.com/liangyt123/stepharbor/internal/batchcollect"
	"github.com/liangyt123/stepharbor/src/queue"
	"github.com/liangyt123/stepharbor/src/scheduler"
)

type applyCall struct {
	ctx      context.Context
	item     queue.ApplyItem
	done     chan error
	lease    time.Duration
	advanced chan queue.AdvanceResult
	queuedAt time.Time
}

type applyBatcher struct {
	store         queue.BatchApplier
	size          int
	delay         time.Duration
	input         chan applyCall
	resources     *scheduler.Resources
	adaptive      bool
	opportunistic bool
	observe       func(PersistenceBatch)
	shards        []*applyBatcher
	pending       atomic.Int64
	controller    *persistenceController
}

func newApplyBatcher(store queue.BatchApplier, size int, delay time.Duration, capacity int) *applyBatcher {
	return &applyBatcher{store: store, size: size, delay: delay, input: make(chan applyCall, capacity)}
}

// Stable routing keeps one job on the same dispatcher even with multiple
// lanes. Only the root owns the shard list and adaptive pending counter.
func (b *applyBatcher) lane(id string) *applyBatcher {
	if len(b.shards) <= 1 {
		return b
	}
	var h uint32 = 2166136261
	for i := 0; i < len(id); i++ {
		h = (h ^ uint32(id[i])) * 16777619
	}
	return b.shards[int(h%uint32(len(b.shards)))]
}

func (b *applyBatcher) submit(ctx context.Context, item queue.ApplyItem) error {
	call := applyCall{ctx: ctx, item: item, done: make(chan error, 1)}
	result, err := submitPersistence(b, call, call.done)
	if err != nil {
		return err
	}
	return result
}

func (c applyCall) finish(result queue.AdvanceResult) {
	if c.advanced != nil {
		c.advanced <- result
	} else {
		c.done <- result.Err
	}
}

func (b *applyBatcher) submitAdvance(ctx context.Context, item queue.ApplyItem, lease time.Duration) (queue.Job, error) {
	call := applyCall{ctx: ctx, item: item, lease: lease, advanced: make(chan queue.AdvanceResult, 1)}
	result, err := submitPersistence(b, call, call.advanced)
	if err != nil {
		return queue.Job{}, err
	}
	return result.Job, result.Err
}

// Both persistence routes share admission, shard selection and the
// acknowledgment preference on cancellation. Do not replace this with
// batch.Call: ordinary batching may return cancellation instead of an
// already acknowledged durable commit.
func submitPersistence[R any](b *applyBatcher, call applyCall, reply <-chan R) (R, error) {
	b = b.lane(call.item.Job.ID)
	if b.observe != nil || b.controller != nil {
		call.queuedAt = time.Now()
	}
	var zero R
	select {
	case <-call.ctx.Done():
		return zero, call.ctx.Err()
	case b.input <- call:
	}
	return awaitPersistence(call.ctx, reply)
}

func awaitPersistence[R any](ctx context.Context, reply <-chan R) (R, error) {
	select {
	case result := <-reply:
		return result, nil
	case <-ctx.Done():
		// A cancellation after dispatch can leave the remote commit
		// outcome unknown. Prefer an already acknowledged result.
		select {
		case result := <-reply:
			return result, nil
		default:
			var zero R
			return zero, ctx.Err()
		}
	}
}

func (b *applyBatcher) run(ctx context.Context) {
	calls := make([]applyCall, 0, b.size)
	items := make([]queue.ApplyItem, 0, b.size)
	ordered := make([]applyCall, 0, b.size)
	timer := time.NewTimer(time.Hour)
	timer.Stop()
	defer timer.Stop()
	policy := newBatchDelay(b.delay)
	capacityPolicy := newBatchCapacity(b.size, b.delay)
	var lastDispatch time.Time
	wasProbe := false
	for {
		select {
		case <-ctx.Done():
			return
		case first := <-b.input:
			calls = append(calls, first)
		}
		limit := b.size
		probe := b.controller != nil && b.controller.batchProbe()
		if b.controller != nil {
			if wasProbe && !probe {
				// A surviving Batch route was tested at this capacity.
				// If no route survived, next probe still starts full-size.
				if b.controller.apply.route.Load()&1 != 0 || b.controller.advance.route.Load()&1 != 0 {
					capacityPolicy.startFull()
				}
			}
			if !probe {
				limit = capacityPolicy.current
			}
		}
		wasProbe = probe
		// Drain already queued submissions before choosing adaptive wait.
		collected := batchcollect.Collect(ctx, b.input, calls, limit, nil, nil)
		calls = collected.Items
		if collected.Canceled || collected.Closed {
			return
		}
		wait := b.delay
		if b.controller != nil {
			if !probe {
				wait = capacityPolicy.wait(time.Since(lastDispatch), len(calls))
			}
		} else if b.adaptive {
			wait = policy.wait(time.Since(lastDispatch), len(calls))
		}
		if len(calls) < limit && wait > 0 {
			timer.Reset(wait)
			collected = batchcollect.Collect(ctx, b.input, calls, limit, timer.C, nil)
			calls = collected.Items
			timer.Stop()
			if collected.Canceled || collected.Closed {
				return
			}
		}
		// Drop cancelled submissions before dispatch. Respect the earliest
		// deadline in the remaining batch instead of using an unbounded
		// Worker lifetime context for a shared database transaction.
		n := 0
		var deadline time.Time
		for _, call := range calls {
			if err := call.ctx.Err(); err != nil {
				call.finish(queue.AdvanceResult{Err: err})
				continue
			}
			if d, ok := call.ctx.Deadline(); ok && (deadline.IsZero() || d.Before(deadline)) {
				deadline = d
			}
			calls[n] = call
			n++
		}
		clear(calls[n:])
		calls = calls[:n]
		if n > 0 {
			ordered = groupPersistenceCalls(ordered[:0], calls)
			for _, call := range ordered {
				items = append(items, call.item)
			}
			batchCtx := ctx
			cancel := func() {}
			if !deadline.IsZero() {
				batchCtx, cancel = context.WithDeadline(ctx, deadline)
			}
			sample := batchCapacitySample{items: n, capacity: limit}
			// Independent calls are grouped by operation. Duplicate job IDs,
			// waits and non-opt-in effects are conservative order barriers.
			err := b.resources.Database(batchCtx, func() error {
				for start := 0; start < n; {
					end := start + 1
					for end < n && ordered[end].lease == ordered[start].lease {
						end++
					}
					started := time.Now()
					if b.dispatchPersistence(batchCtx, ordered[start:end], items[start:end]) {
						sample.failed = true
					}
					if b.observe != nil || b.controller != nil {
						duration := time.Since(started)
						var wait time.Duration
						for _, call := range ordered[start:end] {
							if !call.queuedAt.IsZero() {
								wait += started.Sub(call.queuedAt)
							}
						}
						if b.controller != nil {
							sample.groups++
							sample.service += duration
							sample.elapsed += wait + duration*time.Duration(end-start)
						}
						if b.observe != nil {
							b.observe(PersistenceBatch{Advance: ordered[start].lease > 0, Size: end - start, Capacity: limit, Duration: duration, QueueWait: wait / time.Duration(end-start)})
						}
					}
					start = end
				}
				return nil
			})
			cancel()
			if err != nil {
				sample.failed = true
				for _, call := range calls {
					call.finish(queue.AdvanceResult{Err: err})
				}
			}
			lastDispatch = time.Now()
			if b.controller != nil {
				if !probe {
					capacityPolicy.observe(sample)
				}
			} else if b.adaptive {
				policy.observe(n, b.size)
			}
		}
		clear(calls)
		clear(items)
		clear(ordered)
		calls = calls[:0]
		items = items[:0]
	}
}

// dispatchPersistence keeps adapter calls distinct while sharing ordered
// result validation and delivery. It does not retry an ambiguous commit.
func (b *applyBatcher) dispatchPersistence(ctx context.Context, calls []applyCall, items []queue.ApplyItem) bool {
	if calls[0].lease > 0 {
		store, ok := b.store.(queue.BatchAdvancer)
		if !ok {
			return failPersistenceCalls(calls, "worker: batch advance unsupported")
		}
		results := store.AdvanceBatch(ctx, items, calls[0].lease)
		return finishPersistenceResults(calls, results, "worker: invalid advance batch response", func(result queue.AdvanceResult) queue.AdvanceResult {
			return result
		})
	}
	results := b.store.ApplyBatch(ctx, items)
	return finishPersistenceResults(calls, results, "worker: invalid batch response", func(err error) queue.AdvanceResult {
		return queue.AdvanceResult{Err: err}
	})
}

func failPersistenceCalls(calls []applyCall, message string) bool {
	err := errors.New(message)
	for _, call := range calls {
		call.finish(queue.AdvanceResult{Err: err})
	}
	return true
}

func finishPersistenceResults[R any](calls []applyCall, results []R, invalid string, convert func(R) queue.AdvanceResult) bool {
	if len(results) != len(calls) {
		return failPersistenceCalls(calls, invalid)
	}
	failed := false
	for i, call := range calls {
		result := convert(results[i])
		failed = failed || result.Err != nil
		call.finish(result)
	}
	return failed
}
