package ristrettostore

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/liangyt123/stepharbor/plugins/cache"
)

func TestScopedLoaderIsolatesVersionsAndDeduplicates(t *testing.T) {
	c, err := NewScopedLoader(time.Minute, func(_ context.Context, version int, keys []int) (map[int]int, error) {
		result := make(map[int]int, len(keys))
		for _, key := range keys {
			result[key] = version*100 + key
		}
		return result, nil
	}, Config[cache.ScopedKey[int, int], int]{
		Key:     func(k cache.ScopedKey[int, int]) string { return fmt.Sprintf("%d:%d", k.Scope, k.Key) },
		Cost:    func(int) int64 { return 1 },
		HardTTL: 2 * time.Minute, MaxCost: 100, NumCounters: 1000, BufferItems: 64,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	ctx := context.Background()
	for _, version := range []int{1, 2, 1} {
		values, err := c.GetMany(ctx, version, []int{1, 1, 2})
		if err != nil || len(values) != 2 || values[1] != version*100+1 {
			t.Fatalf("version=%d values=%v err=%v", version, values, err)
		}
	}
	if s := c.Stats(); s.Loads != 2 || s.Fresh != 2 || s.Miss != 4 {
		t.Fatalf("stats=%+v", s)
	}
}

func TestScopedLoaderRefreshAndHardExpiry(t *testing.T) {
	soft, hard := time.Minute, 2*time.Minute
	c, err := NewScopedLoader(soft, func(_ context.Context, scope int, keys []int) (map[int]int, error) {
		result := make(map[int]int, len(keys))
		for _, key := range keys {
			result[key] = scope*100 + key
		}
		return result, nil
	}, Config[cache.ScopedKey[int, int], int]{
		Key:     func(k cache.ScopedKey[int, int]) string { return fmt.Sprintf("%d:%d", k.Scope, k.Key) },
		Cost:    func(int) int64 { return 1 },
		HardTTL: hard, MaxCost: 100, NumCounters: 1000, BufferItems: 64,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	ctx := context.Background()
	key := cache.ScopedKey[int, int]{Scope: 1, Key: 1}
	c.backend.Store([]cache.ScopedKey[int, int]{key}, map[cache.ScopedKey[int, int]]int{key: 10}, time.Now().Add(-soft-time.Second))
	for i := 0; i < 2; i++ {
		if got, err := c.Get(ctx, 1, 1); err != nil || got != 10 {
			t.Fatalf("stale value=%d err=%v", got, err)
		}
	}
	if c.Stats().Loads != 0 {
		t.Fatal("stale reads must not block on a load")
	}
	refresh, cancel := context.WithTimeout(ctx, 5*time.Second)
	done := make(chan struct{})
	go func() {
		defer close(done)
		c.Run(refresh)
	}()
	defer func() { cancel(); <-done }()
	for {
		entry, ok := c.backend.Lookup(key)
		if ok && entry.Value == 101 && time.Since(entry.Loaded) < soft {
			break
		}
		select {
		case <-refresh.Done():
			t.Fatal("refresh did not replace stale entry")
		case <-time.After(5 * time.Millisecond):
		}
	}
	if c.Stats().Loads != 1 {
		t.Fatal("stale reads must share one refresh")
	}
	// Clear the fresh value before seeding an expired snapshot.
	cancel()
	<-done
	c.backend.Delete(key)
	c.backend.Store([]cache.ScopedKey[int, int]{key}, map[cache.ScopedKey[int, int]]int{key: 10}, time.Now().Add(-hard-time.Second))
	if _, ok := c.backend.Lookup(key); ok {
		t.Fatal("hard expired value must not be returned")
	}
	if got, err := c.Get(ctx, 1, 1); err != nil || got != 101 || c.Stats().Loads != 2 {
		t.Fatalf("hard miss value=%d err=%v stats=%+v", got, err, c.Stats())
	}
}

func TestScopedLoaderMissingZeroPolicy(t *testing.T) {
	cfg := Config[cache.ScopedKey[int, int], []int]{
		Key:     func(k cache.ScopedKey[int, int]) string { return fmt.Sprintf("%d:%d", k.Scope, k.Key) },
		Cost:    func(v []int) int64 { return int64(len(v)) },
		HardTTL: time.Minute, MaxCost: 100, NumCounters: 1000, BufferItems: 64,
	}
	load := func(context.Context, int, []int) (map[int][]int, error) { return nil, nil }
	strict, err := NewScopedLoader(time.Minute, load, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer strict.Close()
	if _, err := strict.Get(context.Background(), 1, 2); err == nil {
		t.Fatal("strict loader accepted missing key")
	}
	negative, err := NewScopedLoader(time.Minute, load, cfg, WithMissingZero[int, int, []int](true))
	if err != nil {
		t.Fatal(err)
	}
	defer negative.Close()
	for i := 0; i < 2; i++ {
		values, err := negative.GetMany(context.Background(), 1, []int{2})
		if value, ok := values[2]; err != nil || !ok || value != nil {
			t.Fatalf("negative load: %v %v", values, err)
		}
	}
	if stats := negative.Stats(); stats.Loads != 1 || stats.Fresh != 1 {
		t.Fatalf("negative entry not cached: %+v", stats)
	}
}

func TestStorePreservesFreshnessAcrossPrimaryAndShadow(t *testing.T) {
	for _, shadowTTL := range []time.Duration{-1, time.Minute} {
		t.Run(fmt.Sprintf("shadow=%s", shadowTTL), func(t *testing.T) {
			store, err := New(Config[string, int]{
				Key: func(key string) string { return key }, Cost: func(int) int64 { return 1 },
				HardTTL: 2 * time.Minute, MaxCost: 32, NumCounters: 100, BufferItems: 64, ShadowTTL: shadowTTL,
			})
			if err != nil {
				t.Fatal(err)
			}
			defer store.Close()
			now := time.Now()
			store.Store([]string{"key"}, map[string]int{"key": 2}, now.Add(-time.Minute))
			store.cache.Wait()
			ttl, ok := store.cache.GetTTL("key")
			if !ok || ttl <= 0 || ttl > time.Minute {
				t.Fatalf("native TTL = %s, found %v", ttl, ok)
			}
			store.Store([]string{"key"}, map[string]int{"key": 1}, now.Add(-90*time.Second))
			store.cache.Wait()
			if entry, ok := store.Lookup("key"); !ok || entry.Value != 2 {
				t.Fatalf("out-of-order load replaced the newer value: %+v, %v", entry, ok)
			}
			if shadowTTL > 0 {
				store.Delete("key")
				store.Store([]string{"key"}, map[string]int{"key": 1}, now)
				store.cache.Wait()
				if entry, ok := store.Lookup("key"); ok {
					t.Fatalf("older load resurrected deleted value: %+v", entry)
				}
			}
		})
	}
}
