package worker

import (
	"context"
	"testing"
	"time"

	"github.com/liangyt123/stepharbor/src/queue"
)

func TestPersistenceShardsRouteAndRunConcurrently(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	store := &blockingBatch{entered: make(chan string, 2), release: make(chan struct{})}
	a := newApplyBatcher(store, 1, 0, 2)
	b := newApplyBatcher(store, 1, 0, 2)
	a.shards = []*applyBatcher{a, b}
	if a.lane("a") != a.lane("a") || a.lane("a") == a.lane("b") {
		t.Fatal("routing not stable")
	}
	done := make(chan struct{}, 2)
	for _, lane := range a.shards {
		go func(lane *applyBatcher) { lane.run(ctx); done <- struct{}{} }(lane)
	}
	defer func() { cancel(); <-done; <-done }()
	errs := make(chan error, 2)
	for _, id := range []string{"a", "b"} {
		go func(id string) { errs <- a.submit(ctx, queue.ApplyItem{Job: queue.Job{ID: id}}) }(id)
	}
	for range 2 {
		select {
		case <-store.entered:
		case <-ctx.Done():
			t.Fatal("independent dispatchers did not overlap")
		}
	}
	close(store.release)
	for range 2 {
		if err := <-errs; err != nil {
			t.Fatal(err)
		}
	}
}

type blockingBatch struct {
	entered chan string
	release chan struct{}
}

func (b *blockingBatch) ApplyBatch(ctx context.Context, items []queue.ApplyItem) []error {
	b.entered <- items[0].Job.ID
	select {
	case <-b.release:
		return make([]error, len(items))
	case <-ctx.Done():
		return []error{ctx.Err()}
	}
}
