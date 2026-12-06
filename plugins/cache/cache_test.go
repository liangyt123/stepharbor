package cache

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestGroupCoalescesAndIgnoresOldOwner(t *testing.T) {
	var g Group[string, int]
	first, owned := g.Claim("a")
	if !owned {
		t.Fatal("first caller must own flight")
	}
	follower, owned := g.Claim("a")
	if owned || first != follower {
		t.Fatal("duplicate flight")
	}
	g.Complete(first, 7, nil)
	if got, err := follower.Wait(context.Background()); got != 7 || err != nil {
		t.Fatalf("got %d, %v", got, err)
	}
	next, owned := g.Claim("a")
	if !owned || next == first {
		t.Fatal("completed flight reused")
	}
	g.Complete(first, 9, nil)
	g.Complete(next, 8, nil)
	if got, err := next.Wait(context.Background()); got != 8 || err != nil {
		t.Fatalf("got %d, %v", got, err)
	}
}

func TestPolicyAndTTLMap(t *testing.T) {
	p := Policy{SoftTTL: time.Second, HardTTL: 2 * time.Second}
	if p.State(0) != Fresh || p.State(time.Second) != Stale ||
		p.State(2*time.Second) != Miss || p.State(-time.Second) != Miss {
		t.Fatal("invalid freshness boundaries")
	}
	var m TTLMap[int, string]
	m.Put(1, "one", time.Hour)
	if v, ok := m.Get(1); !ok || v != "one" {
		t.Fatal("missing entry")
	}
	m.Put(1, "one", 0)
	if _, ok := m.Get(1); ok {
		t.Fatal("expired entry returned")
	}
	m.Put(2, "two", time.Hour)
	m.Clear()
	if _, ok := m.Get(2); ok {
		t.Fatal("clear failed")
	}
}

func TestSWRBatchAndConcurrentMiss(t *testing.T) {
	var mu sync.Mutex
	entries := make(map[int]Entry[int])
	var loads atomic.Int64
	started := make(chan struct{})
	release := make(chan struct{})
	c := NewSWR(Options[int, int]{
		Policy:         Policy{SoftTTL: time.Minute, HardTTL: time.Hour},
		RefreshBuffer:  2,
		RefreshTimeout: time.Second,
		Lookup: func(k int) (Entry[int], bool) {
			mu.Lock()
			defer mu.Unlock()
			v, ok := entries[k]
			return v, ok
		},
		Load: func(ctx context.Context, keys []int) (map[int]int, error) {
			if loads.Add(1) == 1 {
				close(started)
			}
			select {
			case <-release:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
			out := make(map[int]int)
			for _, k := range keys {
				out[k] = 2 * k
			}
			return out, nil
		},
		Store: func(keys []int, values map[int]int, loaded time.Time) {
			mu.Lock()
			defer mu.Unlock()
			for _, k := range keys {
				entries[k] = Entry[int]{Value: values[k], Loaded: loaded}
			}
		},
	})
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	done := make(chan error, 2)
	go func() {
		v, err := c.GetMany(ctx, []int{1, 2, 1})
		if err == nil && (len(v) != 2 || v[1] != 2 || v[2] != 4) {
			err = errors.New("unexpected batch")
		}
		done <- err
	}()
	<-started
	go func() {
		v, err := c.Get(ctx, 1)
		if err == nil && v != 2 {
			err = errors.New("unexpected follower")
		}
		done <- err
	}()
	close(release)
	for i := 0; i < 2; i++ {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
	if loads.Load() != 1 {
		t.Fatalf("loads: %d", loads.Load())
	}
}

func TestSWRStaleRefreshAndFailure(t *testing.T) {
	var mu sync.Mutex
	entry := Entry[string]{Value: "old", Loaded: time.Now().Add(-2 * time.Minute)}
	refreshed := make(chan struct{})
	c := NewSWR(Options[int, string]{
		Policy:         Policy{SoftTTL: time.Minute, HardTTL: time.Hour},
		RefreshBuffer:  2,
		RefreshTimeout: time.Second,
		Lookup: func(_ int) (Entry[string], bool) {
			mu.Lock()
			defer mu.Unlock()
			return entry, true
		},
		Load: func(_ context.Context, _ []int) (map[int]string, error) {
			return map[int]string{1: "new"}, nil
		},
		Store: func(_ []int, values map[int]string, loaded time.Time) {
			mu.Lock()
			entry = Entry[string]{Value: values[1], Loaded: loaded}
			mu.Unlock()
			close(refreshed)
		},
	})
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if v, err := c.Get(ctx, 1); v != "old" || err != nil {
		t.Fatalf("stale: %q %v", v, err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		c.Run(ctx)
	}()
	select {
	case <-refreshed:
	case <-ctx.Done():
		t.Fatal("refresh timed out")
	}
	if v, err := c.Get(ctx, 1); v != "new" || err != nil {
		t.Fatalf("fresh: %q %v", v, err)
	}
	cancel()
	<-done
}
