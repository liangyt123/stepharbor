package scheduler

import (
	"context"
	"sync/atomic"
	"testing"
	"time"
)

func TestRunClaimedTasksReleasesAndJoins(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	resources := NewResources(ResourceConfig{CPUSlots: 1, NetworkSlots: 1, LiveSlots: 2})
	var executed, cleaned atomic.Int64
	RunClaimedTasks(ctx, resources, 1, func() ClaimedLoop[int] {
		claimed := false
		return ClaimedLoop[int]{
			Claim: func(ctx context.Context) ([]int, error) {
				if claimed {
					<-ctx.Done()
					return nil, ctx.Err()
				}
				claimed = true
				if !resources.Reserve(ctx) || !resources.TryReserve() {
					t.Error("could not reserve test permits")
					cancel()
					return nil, context.Canceled
				}
				return []int{1, 2}, nil
			},
			RetryDelay: func(error) time.Duration { return time.Millisecond },
			Prepare:    func(item int) bool { return item == 2 },
			Execute: func(ctx context.Context, item int) {
				if ScopeFrom(ctx) == nil || item != 2 {
					t.Error("unexpected execution scope or item")
				}
				executed.Add(1)
				cancel()
			},
			Cleanup: func(context.Context, int) { cleaned.Add(1) },
		}
	})
	if executed.Load() != 1 || cleaned.Load() != 1 {
		t.Fatalf("executed=%d cleaned=%d", executed.Load(), cleaned.Load())
	}
	if stats := resources.Stats(); stats.LiveUsed != 0 || stats.CPUUsed != 0 {
		t.Fatalf("permits leaked: live=%d cpu=%d", stats.LiveUsed, stats.CPUUsed)
	}
}
