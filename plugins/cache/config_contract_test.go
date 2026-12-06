package cache

import (
	"context"
	"testing"
	"time"
)

func TestExplicitZeroRefreshRate(t *testing.T) {
	c := NewSWR(Options[string, int]{
		Policy:        Policy{SoftTTL: time.Minute, HardTTL: time.Hour},
		RefreshBuffer: 1, RefreshTimeout: time.Second,
		RefreshRateSet: true,
		Lookup: func(string) (Entry[int], bool) {
			return Entry[int]{Value: 42, Loaded: time.Now().Add(-2 * time.Minute)}, true
		},
		Load: func(context.Context, []string) (map[string]int, error) {
			return nil, nil
		},
		Store: func([]string, map[string]int, time.Time) {},
	})
	defer c.Close()
	got, err := c.Get(context.Background(), "key")
	if err != nil || got != 42 {
		t.Fatalf("value=%d err=%v", got, err)
	}
	if stats := c.Stats(); stats.RefreshSampledOut != 1 || stats.Loads != 0 {
		t.Fatalf("explicit zero ignored: %+v", stats)
	}
}
