package ristrettostore

import (
	"reflect"
	"testing"
	"time"
)

func TestRegionOwnsPolicyAndCounters(t *testing.T) {
	pool, err := NewPool(PoolConfig{NumCounters: 100, MaxCost: 4096, BufferItems: 64})
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	region := BindRegion(pool, RegionPolicy[[]int]{
		TTL:   time.Minute,
		Cost:  func(_ string, v []int) int64 { return int64(len(v)) },
		Allow: func(v []int) bool { return len(v) > 0 },
		Clone: func(v []int) []int { return append([]int(nil), v...) },
		Track: true,
	})
	if _, ok := region.Get("missing"); ok {
		t.Fatal("unexpected hit")
	}
	value := []int{1, 2}
	if !region.Put("key", value) || region.Put("invalid", nil) {
		t.Fatal("unexpected admission")
	}
	value[0] = 9
	pool.Wait()
	got, ok := region.Get("key")
	if !ok || !reflect.DeepEqual(got, []int{1, 2}) {
		t.Fatalf("write clone lost: %v %v", got, ok)
	}
	got[0] = 8
	if got, ok = region.Get("key"); !ok || got[0] != 1 {
		t.Fatalf("read clone lost: %v %v", got, ok)
	}
	region.Delete("key")
	pool.Wait()
	if _, ok := region.Get("key"); ok {
		t.Fatal("delete lost")
	}
	if got := region.Stats(); got.Hits != 2 || got.Misses != 2 {
		t.Fatalf("stats: %+v", got)
	}
}
