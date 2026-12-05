package workflow

import (
	"context"
	"errors"
	"time"

	"stepharbor/src/queue"
)

// AwaitResult waits for the durable result, not a notification payload.
// Local commit notifications are optional; polling handles cross-process
// commits and missed hints. Only ErrResultPending is retried. A missing or
// failed job without a result waits until the caller's context expires.
func (p *Plan[S, R]) AwaitResult(ctx context.Context, store queue.ResultReader, id string, poll time.Duration) (R, error) {
	var zero R
	if store == nil || id == "" || poll < 0 {
		return zero, errors.New("workflow: invalid result wait")
	}
	if poll == 0 {
		poll = 500 * time.Millisecond
	}
	timer := time.NewTimer(time.Hour)
	timer.Stop()
	defer timer.Stop()
	for {
		if err := ctx.Err(); err != nil {
			return zero, err
		}
		var signal <-chan struct{}
		release := func() {}
		if source, ok := store.(queue.ResultSource); ok {
			signal, release = source.SubscribeResult(id)
		}
		out, err := p.LoadResult(ctx, store, id)
		if !errors.Is(err, queue.ErrResultPending) {
			release()
			return out, err
		}
		timer.Reset(poll)
		select {
		case <-ctx.Done():
			timer.Stop()
			release()
			return zero, ctx.Err()
		case <-signal:
		case <-timer.C:
		}
		timer.Stop()
		release()
	}
}
