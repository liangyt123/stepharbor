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

func TestRefreshCloseBeforeStart(t *testing.T) {
	c := NewSWR(Options[int, int]{
		Policy:         Policy{SoftTTL: time.Minute, HardTTL: time.Hour},
		RefreshBuffer:  1,
		RefreshTimeout: time.Second,
		Lookup: func(int) (Entry[int], bool) {
			return Entry[int]{}, false
		},
		Load: func(_ context.Context, keys []int) (map[int]int, error) {
			return map[int]int{keys[0]: 42}, nil
		},
		Store: func([]int, map[int]int, time.Time) {},
	})
	f, _ := c.flights.Claim(1)
	c.offer([]*Flight[int, int]{f})
	c.Close()
	c.Close()
	if _, err := f.Wait(context.Background()); !errors.Is(err, context.Canceled) {
		t.Fatalf("queued flight: %v", err)
	}
	if err := c.Start(context.Background()); err == nil {
		t.Fatal("closed refresh service restarted")
	}
	if got, err := c.Get(context.Background(), 1); err != nil || got != 42 {
		t.Fatalf("foreground load after refresh close: %d, %v", got, err)
	}
}

func TestLoadResourceAppliesOnlyToLoads(t *testing.T) {
	admissions := 0
	loaded := time.Now()
	c := NewSWR(Options[int, int]{
		Policy:         Policy{SoftTTL: time.Minute, HardTTL: time.Hour},
		RefreshBuffer:  1,
		RefreshTimeout: time.Second,
		LoadResource: func(ctx context.Context, run func(context.Context) error) error {
			admissions++
			return run(ctx)
		},
		Lookup: func(k int) (Entry[int], bool) {
			return Entry[int]{Value: 7, Loaded: loaded}, k == 1
		},
		Load: func(_ context.Context, keys []int) (map[int]int, error) {
			return map[int]int{keys[0]: 42}, nil
		},
		Store: func([]int, map[int]int, time.Time) {},
	})
	defer c.Close()
	if got, err := c.Get(context.Background(), 1); err != nil || got != 7 || admissions != 0 {
		t.Fatalf("fresh hit: %d, %v, admissions=%d", got, err, admissions)
	}
	if got, err := c.Get(context.Background(), 2); err != nil || got != 42 || admissions != 1 {
		t.Fatalf("miss: %d, %v, admissions=%d", got, err, admissions)
	}
}

func BenchmarkSWRFreshHit(b *testing.B) {
	entry := Entry[int]{Value: 42, Loaded: time.Now()}
	c := NewSWR(Options[int, int]{
		Policy:         Policy{SoftTTL: time.Hour, HardTTL: 2 * time.Hour},
		RefreshBuffer:  1,
		RefreshTimeout: time.Second,
		Lookup:         func(int) (Entry[int], bool) { return entry, true },
		Load: func(context.Context, []int) (map[int]int, error) {
			panic("fresh hit unexpectedly loaded")
		},
		Store: func([]int, map[int]int, time.Time) {},
	})
	defer c.Close()
	ctx := context.Background()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if got, err := c.Get(ctx, 1); err != nil || got != 42 {
			b.Fatal(got, err)
		}
	}
}
