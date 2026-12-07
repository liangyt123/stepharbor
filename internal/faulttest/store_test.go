package faulttest

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/liangyt123/stepharbor/src/queue"
)

type countingStore struct {
	queue.Store
	applies atomic.Int64
}

func (s *countingStore) Apply(context.Context, queue.Job, queue.Transition) error {
	s.applies.Add(1)
	return nil
}

func TestConcurrentFiniteFaults(t *testing.T) {
	base := &countingStore{}
	store := New(base)
	cause := errors.New("injected")
	for range 7 {
		store.Add(Apply, Fault{JobID: "target", Err: cause})
	}
	var rejected atomic.Int64
	var wg sync.WaitGroup
	for range 32 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := store.Apply(context.Background(), queue.Job{ID: "target"}, queue.Transition{}); errors.Is(err, cause) {
				rejected.Add(1)
			} else if err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if rejected.Load() != 7 || base.applies.Load() != 25 || store.Stats(Apply) != (Stats{Calls: 32, Injected: 7}) {
		t.Fatalf("rejected=%d forwarded=%d stats=%+v", rejected.Load(), base.applies.Load(), store.Stats(Apply))
	}
}

func TestFaultMatchingAndCancellation(t *testing.T) {
	base := &countingStore{}
	store := New(base)
	store.Add(Apply, Fault{JobID: "target", Delay: time.Hour})
	if err := store.Apply(context.Background(), queue.Job{ID: "other"}, queue.Transition{}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if err := store.Apply(ctx, queue.Job{ID: "target"}, queue.Transition{}); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("delay did not respect deadline: %v", err)
	}
	if base.applies.Load() != 1 || store.Stats(Apply) != (Stats{Calls: 2, Injected: 1}) {
		t.Fatalf("forwarded=%d stats=%+v", base.applies.Load(), store.Stats(Apply))
	}
	if err := store.Apply(context.Background(), queue.Job{ID: "target"}, queue.Transition{}); err != nil {
		t.Fatal(err)
	}
}
