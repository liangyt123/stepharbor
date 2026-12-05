package batch

import (
	"context"
	"reflect"
	"testing"
)

func TestSinkOwnershipAndLimit(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s := NewSink[int](2, 3)
	first := []int{1, 2}
	if !s.TrySubmit(ctx, first) || !s.TrySubmit(ctx, []int{3, 4}) {
		t.Fatal("unexpected rejection")
	}
	first[0] = 99
	if s.TrySubmit(ctx, []int{5}) {
		t.Fatal("full sink accepted work")
	}
	var got [][]int
	s.Run(ctx, func(_ context.Context, items []int) {
		got = append(got, append([]int(nil), items...))
		if len(got) == 2 {
			cancel()
		}
	})
	if !reflect.DeepEqual(got, [][]int{{1, 2, 3}, {4}}) {
		t.Fatalf("unexpected batches: %v", got)
	}
}
