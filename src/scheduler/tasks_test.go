package scheduler

import (
	"context"
	"sync/atomic"
	"testing"
	"time"
)

func TestPollRenewsOperationDeadlineAndStopsOnCancel(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	var first context.Context
	var calls int
	Poll(ctx, time.Millisecond, 5*time.Millisecond, func(op context.Context) {
		calls++
		deadline, ok := op.Deadline()
		if !ok || time.Until(deadline) > 5*time.Millisecond {
			t.Fatal("missing per-operation deadline")
		}
		if first == nil {
			first = op
			return
		}
		if first.Err() == nil || first == op {
			t.Fatal("poll reused an operation context")
		}
		cancel()
	})
	if calls != 2 {
		t.Fatalf("poll calls: %d, want 2", calls)
	}
}

func TestRunTasksStartsEnabledCopiesAndJoins(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	started := make(chan struct{}, 3)
	finished := make(chan struct{}, 3)
	done := make(chan struct{})
	run := func(ctx context.Context) {
		started <- struct{}{}
		<-ctx.Done()
		finished <- struct{}{}
	}
	go func() {
		RunTasks(ctx, Task{Run: run, Copies: 2}, Task{Run: run}, Task{Disabled: true})
		close(done)
	}()
	for i := 0; i < 3; i++ {
		select {
		case <-started:
		case <-ctx.Done():
			t.Fatal("task did not start")
		}
	}
	cancel()
	select {
	case <-done:
		if len(finished) != 3 {
			t.Fatalf("joined %d tasks, want 3", len(finished))
		}
	case <-time.After(time.Second):
		t.Fatal("task group did not stop")
	}
}

func TestParallelEachBoundsConcurrencyAndVisitsEveryItem(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	items := []int{0, 1, 2, 3, 4}
	var active atomic.Int64
	var seen [5]atomic.Int64
	entered := make(chan struct{}, len(items))
	release := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		ParallelEach(ctx, items, 2, func(ctx context.Context, item int) {
			defer active.Add(-1)
			if n := active.Add(1); n > 2 {
				t.Errorf("concurrency limit exceeded: %d", n)
			}
			seen[item].Add(1)
			entered <- struct{}{}
			select {
			case <-ctx.Done():
			case <-release:
			}
		})
	}()
	for i := 0; i < 2; i++ {
		select {
		case <-entered:
		case <-ctx.Done():
			t.Fatal("callbacks did not run concurrently")
		}
	}
	close(release)
	select {
	case <-done:
	case <-ctx.Done():
		t.Fatal("callbacks did not finish")
	}
	for i := range seen {
		if n := seen[i].Load(); n != 1 {
			t.Fatalf("item %d ran %d times", i, n)
		}
	}
}

func TestPeriodicStopsAfterCancellation(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	calls := 0
	task := Periodic(time.Millisecond, func() {
		calls++
		cancel()
	})
	task.Run(ctx)
	if calls != 1 {
		t.Fatalf("periodic calls: %d, want 1", calls)
	}
	task.Run(ctx)
	if calls != 1 {
		t.Fatal("periodic invoked callback after cancellation")
	}
}
