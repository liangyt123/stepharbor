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

func TestSWRTierPolicySeparatesHitsAndAuthority(t *testing.T) {
	ctx := context.Background()
	local := map[int]Entry[int]{}
	lower := map[int]int{1: 10}
	lookups, admissions, loads, fills, cacheErrors := 0, 0, 0, 0, 0
	c := NewSWR(Options[int, int]{
		Policy:         Policy{SoftTTL: time.Minute, HardTTL: time.Hour},
		RefreshBuffer:  1,
		RefreshTimeout: time.Second,
		Tiers: []BatchTier[int, int]{{
			Lookup: func(_ context.Context, keys []int) (map[int]int, error) {
				lookups++
				if keys[0] == 4 {
					return nil, errors.New("tier unavailable")
				}
				result := map[int]int{}
				for _, key := range keys {
					if v, ok := lower[key]; ok {
						result[key] = v
					}
				}
				return result, nil
			},
			Fill: func(_ context.Context, values map[int]int) error {
				fills++
				for k, v := range values {
					lower[k] = v
				}
				return nil
			},
		}},
		OnCacheError: func(error) { cacheErrors++ },
		LoadResource: func(ctx context.Context, run func(context.Context) error) error {
			admissions++
			return run(ctx)
		},
		Lookup: func(k int) (Entry[int], bool) { v, ok := local[k]; return v, ok },
		Load: func(_ context.Context, keys []int) (map[int]int, error) {
			loads++
			values := map[int]int{}
			for _, k := range keys {
				if k != 3 {
					values[k] = k * 100
				}
			}
			return values, nil
		},
		Store: func(keys []int, values map[int]int, loaded time.Time) {
			for _, k := range keys {
				local[k] = Entry[int]{Value: values[k], Loaded: loaded}
			}
		},
	})
	defer c.Close()
	for i := 0; i < 2; i++ {
		if v, err := c.Get(ctx, 1); err != nil || v != 10 {
			t.Fatalf("tier/local hit: %d %v", v, err)
		}
	}
	if lookups != 1 || admissions != 0 || loads != 0 || fills != 0 || c.Stats().Loads != 0 {
		t.Fatal("tier or local hit invoked authority")
	}
	if v, err := c.Get(ctx, 2); err != nil || v != 200 || lower[2] != 200 || admissions != 1 || c.Stats().Loads != 1 {
		t.Fatalf("authority miss: %d %v, lower=%v admissions=%d", v, err, lower, admissions)
	}
	// Drive the actual refresh operation synchronously without relying on timers.
	flight, owned := c.flights.Claim(1)
	if !owned {
		t.Fatal("refresh flight unexpectedly owned")
	}
	c.fill(ctx, []*Flight[int, int]{flight}, c.refreshLoader.Execute)
	if v, err := flight.Wait(ctx); err != nil || v != 100 || lower[1] != 100 || local[1].Value != 100 || lookups != 2 || admissions != 2 || c.Stats().Loads != 2 {
		t.Fatalf("refresh reused tier or skipped admission: %d %v", v, err)
	}
	if _, err := c.Get(ctx, 3); err == nil || fills != 2 {
		t.Fatal("incomplete authority result was accepted or filled")
	}
	if v, err := c.Get(ctx, 4); err != nil || v != 400 || cacheErrors != 1 || admissions != 4 || loads != 4 || c.Stats().Loads != 4 {
		t.Fatalf("tier failure fallback: %d %v, errors=%d admissions=%d loads=%d", v, err, cacheErrors, admissions, loads)
	}
}

func TestSWRLoadsCountOnlyAdmittedAuthority(t *testing.T) {
	denied := errors.New("denied")
	failed := errors.New("authority failed")
	admit := false
	c := NewSWR(Options[int, int]{
		Policy:        Policy{SoftTTL: time.Minute, HardTTL: time.Hour},
		RefreshBuffer: 1, RefreshTimeout: time.Second,
		Lookup: func(int) (Entry[int], bool) { return Entry[int]{}, false },
		Store:  func([]int, map[int]int, time.Time) {},
		LoadResource: func(ctx context.Context, run func(context.Context) error) error {
			if !admit {
				return denied
			}
			return run(ctx)
		},
		Load: func(context.Context, []int) (map[int]int, error) { return nil, failed },
	})
	defer c.Close()
	ctx := context.Background()
	if _, err := c.Get(ctx, 1); !errors.Is(err, denied) {
		t.Fatal(err)
	}
	if s := c.Stats(); s.Loads != 0 || s.LoadErrors != 1 {
		t.Fatal(s)
	}
	admit = true
	if _, err := c.Get(ctx, 1); !errors.Is(err, failed) {
		t.Fatal(err)
	}
	if s := c.Stats(); s.Loads != 1 || s.LoadErrors != 2 {
		t.Fatal(s)
	}
	flight, owned := c.flights.Claim(1)
	if !owned {
		t.Fatal("flight already owned")
	}
	c.fill(ctx, []*Flight[int, int]{flight}, c.refreshLoader.Execute)
	if _, err := flight.Wait(ctx); !errors.Is(err, failed) {
		t.Fatal(err)
	}
	if s := c.Stats(); s.Loads != 2 || s.LoadErrors != 3 {
		t.Fatal(s)
	}
}
