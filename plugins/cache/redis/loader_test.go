package rediscache

import (
	"context"
	"testing"

	"github.com/liangyt123/stepharbor/plugins/cache"
)

func TestDisabledLoaderUsesAuthorityWithoutCacheMetrics(t *testing.T) {
	calls := 0
	c := New(nil, func(string) bool { return true }, WithLoad(func(_ context.Context, id string) (string, error) {
		calls++
		return id, nil
	}))
	for i := 0; i < 2; i++ {
		if value, err := c.Get(context.Background(), "id"); err != nil || value != "id" {
			t.Fatalf("value=%q err=%v", value, err)
		}
	}
	if calls != 2 || c.Stats() != (Stats{}) {
		t.Fatalf("calls=%d stats=%+v", calls, c.Stats())
	}
}

func TestTierDoesNotRequireSingleKeyAuthority(t *testing.T) {
	ctx := context.Background()
	c := New(nil, func(string) bool { return true })
	if _, err := c.Get(ctx, "id"); err == nil {
		t.Fatal("tier-only cache unexpectedly supports read-through")
	}
	calls := 0
	reader, err := cache.NewBatchReader(cache.BatchPolicy[string, string]{
		Tiers: []cache.BatchTier[string, string]{c.Tier()},
		Load: func(_ context.Context, keys []string) (map[string]string, error) {
			calls++
			if len(keys) != 1 || keys[0] != "id" {
				t.Fatalf("unexpected keys: %v", keys)
			}
			return map[string]string{"id": "value"}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	values, err := reader.GetMany(ctx, []string{"id", "id"})
	if err != nil || values["id"] != "value" || calls != 1 || c.Stats() != (Stats{}) {
		t.Fatalf("values=%v calls=%d stats=%+v err=%v", values, calls, c.Stats(), err)
	}
}
