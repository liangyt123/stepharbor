// Package batchcollect shares bounded collection mechanics, without owning
// admission, dispatch, result delivery or persistence policy.
package batchcollect

import (
	"context"
	"time"
)

// Result describes the collection boundary. Pending belongs to the next batch
// when a group changes. Closed and Canceled are independent of item count.
type Result[T any] struct {
	Items      []T
	Pending    T
	HasPending bool
	Closed     bool
	Canceled   bool
	TimedOut   bool
}

// Collect extends items up to limit. A nil deadline drains immediately
// available work; otherwise it waits for work or the caller's timer.
// The caller owns the timer and the borrowed slice, including all cleanup.
func Collect[T any](ctx context.Context, queue <-chan T, items []T, limit int, deadline <-chan time.Time, accept func(T) bool) Result[T] {
	out := Result[T]{Items: items}
	for len(out.Items) < limit {
		var next T
		var ok bool
		if deadline == nil {
			select {
			case <-ctx.Done():
				out.Canceled = true
				return out
			case next, ok = <-queue:
			default:
				return out
			}
		} else {
			select {
			case <-ctx.Done():
				out.Canceled = true
				return out
			case <-deadline:
				out.TimedOut = true
				return out
			case next, ok = <-queue:
			}
		}
		if !ok {
			out.Closed = true
			return out
		}
		if accept != nil && !accept(next) {
			out.Pending, out.HasPending = next, true
			return out
		}
		out.Items = append(out.Items, next)
	}
	return out
}
