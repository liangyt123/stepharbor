// Package ctxwait provides the shared cancelable timer wait for queue and worker.
package ctxwait

import (
	"context"
	"time"
)

// Wait returns true when the timer fires, or false when cancellation wins.
func Wait(ctx context.Context, delay time.Duration) bool {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}
