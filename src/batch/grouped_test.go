package batch

import (
	"context"
	"reflect"
	"testing"
	"time"
)

func TestRunGroupedPreservesBoundaries(t *testing.T) {
	for _, wait := range []time.Duration{0, time.Second} {
		queue := make(chan int, 6)
		for _, n := range []int{11, 12, 21, 22, 23, 11} {
			queue <- n
		}
		close(queue)
		var got [][]int
		RunGrouped(context.Background(), queue, Options{MaxSize: 2, MaxWait: wait},
			func(a, b int) bool { return a/10 == b/10 },
			func(items []int) { got = append(got, append([]int(nil), items...)) },
			func(items []int) { t.Fatalf("unexpected discard: %v", items) })
		want := [][]int{{11, 12}, {21, 22}, {23}, {11}}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("batches = %v, want %v", got, want)
		}
	}
}

func TestRunGroupedCancellationDiscardsLookahead(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	queue := make(chan int, 2)
	queue <- 1
	queue <- 2
	var handled, discarded []int
	RunGrouped(ctx, queue, Options{MaxSize: 4, MaxWait: time.Second},
		func(a, b int) bool { return a == b },
		func(items []int) {
			handled = append(handled, items...)
			cancel()
		}, func(items []int) { discarded = append(discarded, items...) })
	if !reflect.DeepEqual(handled, []int{1}) || !reflect.DeepEqual(discarded, []int{2}) {
		t.Fatalf("handled=%v discarded=%v", handled, discarded)
	}
}

func TestRunGroupedCancellationDiscardsCollected(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	queue := make(chan int, 2)
	queue <- 1
	queue <- 2
	var discarded []int
	RunGrouped(ctx, queue, Options{MaxSize: 4, MaxWait: time.Second},
		func(a, b int) bool {
			cancel()
			return true
		}, func(items []int) {
			t.Fatalf("unexpected handler: %v", items)
		}, func(items []int) { discarded = append(discarded, items...) })
	if !reflect.DeepEqual(discarded, []int{1, 2}) {
		t.Fatalf("discarded=%v", discarded)
	}
}
