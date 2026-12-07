package ristrettostore_test

import (
	"sync/atomic"
	"testing"
	"time"

	ristrettostore "github.com/liangyt123/stepharbor/plugins/cache/ristretto"
)

func TestStoreBoundsCostAndRejectsExpiredEntries(t *testing.T) {
	var rejected atomic.Int64
	store, err := ristrettostore.New(ristrettostore.Config[string, []int]{
		Key:     func(key string) string { return key },
		Cost:    func(values []int) int64 { return int64(len(values)) },
		HardTTL: time.Minute, MaxCost: 1, NumCounters: 10, BufferItems: 64,
		OnReject: func() { rejected.Add(1) },
	})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	store.Store([]string{"empty", "oversized"}, map[string][]int{"oversized": {1, 2}}, time.Now())
	if entry, ok := store.Lookup("empty"); !ok || len(entry.Value) != 0 {
		t.Fatalf("cached negative result: %+v %v", entry, ok)
	}
	if _, ok := store.Lookup("oversized"); ok || rejected.Load() != 1 {
		t.Fatalf("oversized entry: found=%v rejected=%d", ok, rejected.Load())
	}
	store.Store([]string{"expired"}, nil, time.Now().Add(-time.Minute))
	if _, ok := store.Lookup("expired"); ok {
		t.Fatal("returned an entry past its hard TTL")
	}
}

func TestPoolSeparatesTypedNamespacesWithTheSameKey(t *testing.T) {
	pool, err := ristrettostore.NewPool(ristrettostore.PoolConfig{
		NumCounters: 100, MaxCost: 1024, BufferItems: 64,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	names := ristrettostore.Bind[string](pool)
	ranks := ristrettostore.Bind[int](pool)
	otherNames := ristrettostore.Bind[string](pool)
	if !names.SetWithTTL("same", "name", 1, time.Minute) ||
		!ranks.SetWithTTL("same", 3, 1, time.Minute) ||
		!otherNames.SetWithTTL("same", "other", 1, time.Minute) {
		t.Fatal("pool rejected a write into an empty cache")
	}
	pool.Wait()
	if name, ok := names.Get("same"); !ok || name != "name" {
		t.Fatalf("name: %q %v", name, ok)
	}
	if rank, ok := ranks.Get("same"); !ok || rank != 3 {
		t.Fatalf("rank: %d %v", rank, ok)
	}
	if name, ok := otherNames.Get("same"); !ok || name != "other" {
		t.Fatalf("other name: %q %v", name, ok)
	}
}
