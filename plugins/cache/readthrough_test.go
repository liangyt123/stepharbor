package cache

import (
	"context"
	"errors"
	"testing"
)

func TestBoundReader(t *testing.T) {
	ctx := context.Background()
	values := map[string]int{"hit": 1}
	loads, fills := 0, 0
	failure := errors.New("load failed")
	reader := BindReader(ReadPolicy[string, int]{
		Lookup: func(_ context.Context, k string) (int, bool) {
			v, ok := values[k]
			return v, ok
		},
		Load: func(_ context.Context, k string) (int, error) {
			loads++
			if k == "fail" {
				return 0, failure
			}
			return 2, nil
		},
		Fill: func(_ context.Context, k string, v int) {
			fills++
			values[k] = v
		},
	})
	for _, k := range []string{"hit", "miss", "miss"} {
		if _, err := reader.Get(ctx, k); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := reader.Get(ctx, "fail"); !errors.Is(err, failure) {
		t.Fatalf("load failure: %v", err)
	}
	if loads != 2 || fills != 1 {
		t.Fatalf("loads=%d fills=%d", loads, fills)
	}
}
