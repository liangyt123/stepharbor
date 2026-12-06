package cache

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestRefreshShutdownReleasesQueuedAndLookaheadFlights(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	started := make(chan struct{})
	c := NewSWR(Options[int, int]{
		Policy:           Policy{SoftTTL: time.Minute, HardTTL: time.Hour},
		RefreshBuffer:    8,
		RefreshWorkers:   1,
		RefreshBatchSize: 4,
		RefreshBatchWait: time.Second,
		RefreshTimeout:   time.Minute,
		RefreshGroup: func(k int) string {
			if k == 1 {
				return "first"
			}
			return "other"
		},
		Lookup: func(k int) (Entry[int], bool) {
			return Entry[int]{Value: k, Loaded: time.Now().Add(-2 * time.Minute)}, true
		},
		Load: func(ctx context.Context, keys []int) (map[int]int, error) {
			close(started)
			<-ctx.Done()
			return nil, ctx.Err()
		},
		Store: func([]int, map[int]int, time.Time) {},
	})
	flights := make([]*Flight[int, int], 0, 3)
	for _, k := range []int{1, 2, 3} {
		f, owned := c.flights.Claim(k)
		if !owned {
			t.Fatal("unexpected shared flight")
		}
		flights = append(flights, f)
	}
	c.offer(flights)
	done := make(chan struct{})
	go func() {
		c.Run(ctx)
		close(done)
	}()
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal("refresh never started")
	}
	cancel()
	wait, stop := context.WithTimeout(context.Background(), time.Second)
	defer stop()
	select {
	case <-done:
	case <-wait.Done():
		t.Fatal("refresh shutdown did not finish")
	}
	for _, f := range flights {
		select {
		case <-f.done:
		default:
			t.Fatalf("flight %d leaked", f.Key())
		}
		if _, err := f.Wait(context.Background()); !errors.Is(err, context.Canceled) {
			t.Fatalf("flight %d: %v", f.Key(), err)
		}
		if _, owned := c.flights.Claim(f.Key()); !owned {
			t.Fatalf("flight %d still registered", f.Key())
		}
	}
}
