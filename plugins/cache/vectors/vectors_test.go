package cacheplugin

import (
	"context"
	"testing"
	"time"

	"github.com/liangyt123/stepharbor/plugins/cache"
	ristrettostore "github.com/liangyt123/stepharbor/plugins/cache/ristretto"

	"github.com/liangyt123/stepharbor/src/scheduler"
)

func TestVersionedVectorsSharesDatabaseLane(t *testing.T) {
	ctx := context.Background()
	resources := scheduler.NewResources(scheduler.ResourceConfig{CPUSlots: 1, DatabaseSlots: 1})
	calls := 0
	loader, err := VersionedVectors(resources, 1<<20, func(_ context.Context, version int, ids []string) (map[string][][]float32, error) {
		calls++
		if resources.Stats().DatabaseUsed != 1 {
			t.Error("authoritative load bypassed database lane")
		}
		return map[string][][]float32{"present": {{float32(version)}}}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	defer loader.Close()
	for _, version := range []int{1, 1, 2} {
		values, err := loader.GetMany(ctx, version, []string{"present", "absent"})
		if err != nil || len(values["present"]) != 1 || values["present"][0][0] != float32(version) {
			t.Fatalf("version=%d values=%v err=%v", version, values, err)
		}
		if absent, ok := values["absent"]; !ok || absent != nil {
			t.Fatalf("negative entry missing: %v", values)
		}
	}
	if calls != 2 {
		t.Fatalf("authoritative loads=%d, want 2", calls)
	}
	scope, ok := resources.Enter(ctx)
	if !ok {
		t.Fatal("could not enter worker scope")
	}
	defer scope.Leave()
	if _, err := loader.GetMany(scheduler.WithScope(ctx, scope), 3, []string{"present"}); err != nil {
		t.Fatal(err)
	}
	stats := resources.Stats()
	if calls != 3 || stats.DatabaseCalls != 3 || stats.DatabaseUsed != 0 || stats.CPUUsed != 1 {
		t.Fatalf("resource leak or bypass: calls=%d stats=%+v", calls, stats)
	}
}

func TestVersionedVectorsConfiguration(t *testing.T) {
	calls := 0
	loader, err := VersionedVectors(nil, 1<<20,
		func(context.Context, int, []string) (map[string][][]float32, error) {
			return map[string][][]float32{"present": {{1}}}, nil
		},
		WithTTL(time.Minute, 2*time.Minute),
		WithStoreConfig(func(cfg *StoreConfig) { cfg.MaxCost = 2 << 20 }),
		WithLoaderOptions(
			ristrettostore.WithMissingZero[int, string, [][]float32](false),
			ristrettostore.WithLoadResource[int, string, [][]float32](func(ctx context.Context, run func(context.Context) error) error {
				calls++
				return run(ctx)
			}),
		),
	)
	if err != nil {
		t.Fatal(err)
	}
	defer loader.Close()
	if loader.MaxCost() != 2<<20 {
		t.Fatalf("store override lost: %d", loader.MaxCost())
	}
	if _, err := loader.Get(context.Background(), 1, "present"); err != nil {
		t.Fatal(err)
	}
	if _, err := loader.Get(context.Background(), 1, "missing"); err == nil {
		t.Fatal("missing-zero override lost")
	}
	if calls != 2 {
		t.Fatalf("resource override calls = %d", calls)
	}
}

func TestVersionedVectorsInvalidOptions(t *testing.T) {
	load := func(context.Context, int, []string) (map[string][][]float32, error) { return nil, nil }
	for _, option := range []Option{
		nil,
		WithTTL(time.Minute, time.Second),
		WithLoaderOptions(nil),
		WithLoaderOptions(ristrettostore.WithRefreshScheduling[int, string, [][]float32](1, 1, -time.Second, 1)),
		WithLoaderOptions(ristrettostore.WithRefreshScheduling[int, string, [][]float32](1, 1, time.Second, 2)),
	} {
		if loader, err := VersionedVectors(nil, 1<<20, load, option); err == nil {
			loader.Close()
			t.Fatal("expected invalid option error")
		}
	}
}

func TestVersionedVectorsTierOptionPreservesBusinessRead(t *testing.T) {
	ctx := context.Background()
	resources := scheduler.NewResources(scheduler.ResourceConfig{DatabaseSlots: 1})
	type key = cache.ScopedKey[int, string]
	lower := map[key][][]float32{{Scope: 1, Key: "id"}: {{10}}}
	calls := 0
	tier := cache.BatchTier[key, [][]float32]{
		Lookup: func(_ context.Context, keys []key) (map[key][][]float32, error) {
			result := make(map[key][][]float32)
			for _, k := range keys {
				if v, ok := lower[k]; ok {
					result[k] = v
				}
			}
			return result, nil
		},
		Fill: func(_ context.Context, values map[key][][]float32) error {
			for k, v := range values {
				lower[k] = v
			}
			return nil
		},
	}
	loader, err := VersionedVectors(resources, 1<<20, func(_ context.Context, version int, ids []string) (map[string][][]float32, error) {
		calls++
		return map[string][][]float32{"id": {{float32(version)}}}, nil
	}, WithLoaderOptions(ristrettostore.WithTiers(tier)))
	if err != nil {
		t.Fatal(err)
	}
	defer loader.Close()
	for _, version := range []int{1, 2, 1, 2} {
		values, err := loader.GetMany(ctx, version, []string{"id"})
		want := float32(version)
		if version == 1 {
			want = 10
		}
		if err != nil || len(values["id"]) != 1 || values["id"][0][0] != want {
			t.Fatalf("version=%d values=%v err=%v", version, values, err)
		}
	}
	if calls != 1 || resources.Stats().DatabaseCalls != 1 || lower[key{Scope: 2, Key: "id"}][0][0] != 2 {
		t.Fatalf("authority calls=%d stats=%+v lower=%v", calls, resources.Stats(), lower)
	}
}
