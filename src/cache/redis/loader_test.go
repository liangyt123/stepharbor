package rediscache

import (
	"context"
	"testing"
)

func TestDisabledLoaderUsesAuthorityWithoutCacheMetrics(t *testing.T) {
	calls := 0
	c := NewLoader(nil, func(_ context.Context, id string) (string, error) {
		calls++
		return id, nil
	}, func(string) bool { return true })
	for i := 0; i < 2; i++ {
		if value, err := c.Get(context.Background(), "id"); err != nil || value != "id" {
			t.Fatalf("value=%q err=%v", value, err)
		}
	}
	if calls != 2 || c.Stats() != (Stats{}) {
		t.Fatalf("calls=%d stats=%+v", calls, c.Stats())
	}
}
