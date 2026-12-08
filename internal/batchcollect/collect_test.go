package batchcollect

import (
	"context"
	"testing"
	"time"
)

func TestCollectBoundaries(t *testing.T) {
	ctx := context.Background()
	queue := make(chan int, 4)
	queue <- 2
	queue <- 3
	queue <- 4
	out := Collect(ctx, queue, []int{1}, 2, nil, nil)
	if len(out.Items) != 2 || out.Items[1] != 2 || len(queue) != 2 {
		t.Fatalf("limit: %+v", out)
	}
	out = Collect(ctx, queue, []int{2}, 4, nil, func(n int) bool { return n%2 == 0 })
	if !out.HasPending || out.Pending != 3 || len(out.Items) != 1 {
		t.Fatalf("group boundary: %+v", out)
	}
	close(queue)
	out = Collect(ctx, queue, nil, 4, nil, nil)
	if !out.Closed || len(out.Items) != 1 || out.Items[0] != 4 {
		t.Fatalf("close: %+v", out)
	}
}

func TestCollectWaitAndCancellation(t *testing.T) {
	queue := make(chan int)
	ctx, cancel := context.WithCancel(context.Background())
	timer := make(chan time.Time, 1)
	timer <- time.Now()
	out := Collect(ctx, queue, []int{1}, 2, timer, nil)
	if !out.TimedOut || len(out.Items) != 1 {
		t.Fatalf("deadline: %+v", out)
	}
	cancel()
	out = Collect(ctx, queue, []int{1}, 2, timer, nil)
	if !out.Canceled || len(out.Items) != 1 {
		t.Fatalf("cancel: %+v", out)
	}
}
