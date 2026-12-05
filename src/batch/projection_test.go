package batch

import (
	"context"
	"errors"
	"reflect"
	"testing"
)

func TestProjectionRouter(t *testing.T) {
	type query struct {
		kind string
		id   int
	}
	var keys []int
	router := NewProjectionRouter(func(q query) (string, int) { return q.kind, q.id }, map[string]Projection[int, []int]{
		"read": {
			Read: func(_ context.Context, ids []int) []Result[[]int] {
				keys = append(keys, ids...)
				out := make([]Result[[]int], len(ids))
				for i, id := range ids {
					out[i].Value = []int{id}
				}
				return out
			},
			Clone: func(v []int) []int { return append([]int(nil), v...) },
		},
		"broken": {Read: func(context.Context, []int) []Result[[]int] { return nil }},
	})
	ctx := context.Background()
	out := router.Batch(ctx, []query{{"read", 2}, {"broken", 1}, {"read", 2}, {"unknown", 0}, {"read", 3}}).Results
	if !reflect.DeepEqual(keys, []int{2, 3}) || len(out) != 5 {
		t.Fatalf("keys=%v results=%v", keys, out)
	}
	if !errors.Is(out[1].Err, ErrResultCount) || !errors.Is(out[3].Err, ErrConfig) {
		t.Fatalf("unexpected errors: %v", out)
	}
	out[0].Value[0] = 99
	if out[2].Value[0] != 2 || out[4].Value[0] != 3 {
		t.Fatal("shared mutable result or incorrect order")
	}
	value, err := router.Single(ctx, query{"read", 4})
	if err != nil || !reflect.DeepEqual(value, []int{4}) {
		t.Fatalf("single=%v err=%v", value, err)
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := router.Single(canceled, query{"read", 5}); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation: %v", err)
	}
}
