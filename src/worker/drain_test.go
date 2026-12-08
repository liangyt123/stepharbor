package worker

import (
	"context"
	"testing"
	"time"

	"github.com/liangyt123/stepharbor/src/queue"
)

func TestWorkerDrainPreservesPersistence(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	store := &nestedStore{committed: make(chan string, 3)}
	entered := make(chan struct{}, 2)
	release := make(chan struct{})
	drain := make(chan struct{})
	w, err := New(Config{
		Store: store, Kind: "demo.*", Version: "1", Concurrency: 2,
		Handler: func(ctx context.Context, job queue.Job) (queue.Transition, error) {
			entered <- struct{}{}
			select {
			case <-release:
				return queue.Transition{Complete: true}, nil
			case <-ctx.Done():
				return queue.Transition{}, ctx.Err()
			}
		}, Persistence: PersistencePolicy{ApplyBatch: 2}, Scheduling: SchedulingPolicy{ClaimBatch: 2},
	})
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		w.Run(ctx, WithDrain(drain))
	}()
	defer func() { cancel(); <-done }()
	for range 2 {
		select {
		case <-entered:
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	close(drain)
	close(release)
	select {
	case <-done:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if len(store.committed) != 2 {
		t.Fatalf("lost claimed persistence: %d", len(store.committed))
	}
}
