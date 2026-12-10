package workflow

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/liangyt123/stepharbor/src/queue"
)

// AwaitResult waits for the durable result, not a notification payload.
// Local commit notifications are optional; polling handles cross-process
// commits and missed hints. If the reader supports JobInspector, missing,
// failed and cancelled jobs return terminal errors rather than timing out.
func (p *Plan[S, R]) AwaitResult(ctx context.Context, store queue.ResultReader, id string, poll time.Duration) (R, error) {
	var zero R
	if ctx == nil || store == nil || id == "" || poll < 0 {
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
		if errors.Is(err, queue.ErrResultPending) {
			out, err = p.checkPendingResult(ctx, store, id)
		}
		if !errors.Is(err, queue.ErrResultPending) {
			release()
			return out, err
		}
		timer.Reset(poll)
		notified := false
		select {
		case <-ctx.Done():
		case <-signal:
			notified = true
		case <-timer.C:
		}
		timer.Stop()
		release()
		if err := ctx.Err(); err != nil {
			return zero, err
		}
		if notified {
			// Read the durable result directly after a notification. A hint
			// without a result falls back to subscribing before checking.
			out, err := p.LoadResult(ctx, store, id)
			if !errors.Is(err, queue.ErrResultPending) {
				return out, err
			}
		}
	}
}

// The success path reads only the result. Inspect metadata only on a miss.
// Completion may commit between the two reads, so retry the result once
// after seeing done before reporting a missing terminal result.
func (p *Plan[S, R]) checkPendingResult(ctx context.Context, store queue.ResultReader, id string) (R, error) {
	var zero R
	inspector, ok := store.(queue.JobInspector)
	if !ok {
		return zero, queue.ErrResultPending
	}
	s, err := inspector.InspectJob(ctx, id)
	if err != nil {
		return zero, err
	}
	switch s.State {
	case queue.JobReady, queue.JobRunning:
		return zero, queue.ErrResultPending
	case queue.JobDone:
		out, err := p.LoadResult(ctx, store, id)
		if errors.Is(err, queue.ErrResultPending) {
			return zero, queue.ErrResultUnavailable
		}
		return out, err
	case queue.JobFailed:
		return zero, fmt.Errorf("%w: %s", queue.ErrJobFailed, s.LastError)
	case queue.JobCancelled:
		return zero, fmt.Errorf("%w: %s", queue.ErrJobCancelled, s.LastError)
	default:
		return zero, fmt.Errorf("workflow: unexpected job state %q", s.State)
	}
}
