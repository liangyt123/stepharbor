package worker

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/liangyt123/stepharbor/src/queue"
)

type recordingBatch struct {
	mu    sync.Mutex
	sizes []int
}

func (s *recordingBatch) ApplyBatch(_ context.Context, items []queue.ApplyItem) []error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sizes = append(s.sizes, len(items))
	out := make([]error, len(items))
	for i, item := range items {
		if item.Job.ID == "bad" {
			out[i] = queue.ErrLeaseLost
		}
	}
	return out
}
func TestApplyBatcherCoalescesAndIsolatesErrors(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	store := &recordingBatch{}
	b := newApplyBatcher(store, 3, time.Second, 3)
	done := make(chan struct{})
	go func() { defer close(done); b.run(ctx) }()
	defer func() { cancel(); <-done }()
	var wg sync.WaitGroup
	for _, id := range []string{"a", "bad", "c"} {
		wg.Add(1)
		go func(id string) {
			defer wg.Done()
			err := b.submit(ctx, queue.ApplyItem{Job: queue.Job{ID: id}})
			if id == "bad" {
				if !errors.Is(err, queue.ErrLeaseLost) {
					t.Errorf("bad=%v", err)
				}
			} else if err != nil {
				t.Errorf("%s=%v", id, err)
			}
		}(id)
	}
	wg.Wait()
	store.mu.Lock()
	defer store.mu.Unlock()
	if len(store.sizes) != 1 || store.sizes[0] != 3 {
		t.Fatalf("batch sizes %v", store.sizes)
	}
}

func TestApplyBatcherSkipsCancelledBeforeDispatch(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	store := &recordingBatch{}
	b := newApplyBatcher(store, 2, time.Second, 2)
	expired, stop := context.WithCancel(ctx)
	stop()
	a := applyCall{ctx: expired, item: queue.ApplyItem{Job: queue.Job{ID: "cancelled"}}, done: make(chan error, 1)}
	valid := applyCall{ctx: ctx, item: queue.ApplyItem{Job: queue.Job{ID: "valid"}}, done: make(chan error, 1)}
	b.input <- a
	b.input <- valid
	done := make(chan struct{})
	go func() { defer close(done); b.run(ctx) }()
	defer func() { cancel(); <-done }()
	select {
	case err := <-a.done:
		if !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("cancelled item did not finish")
	}
	select {
	case err := <-valid.done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("valid item did not finish")
	}
	store.mu.Lock()
	defer store.mu.Unlock()
	if len(store.sizes) != 1 || store.sizes[0] != 1 {
		t.Fatalf("unexpected batch sizes %v", store.sizes)
	}
}

// Exercise the real collection loop: queued work is not dropped or repeated
// when Auto changes the active capacity. The explicit fixed path is covered
// by the existing coalescing test.
func TestAutoDispatcherUsesBoundedAdaptiveCapacity(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	store := &recordingBatch{}
	b := newApplyBatcher(store, 8, 0, 96)
	b.controller = newPersistenceController(true)
	const total = 96
	results := make([]chan error, total)
	for i := range results {
		results[i] = make(chan error, 1)
		b.input <- applyCall{ctx: ctx, item: queue.ApplyItem{Job: queue.Job{ID: string(rune(1000 + i))}}, done: results[i], queuedAt: time.Now()}
	}
	done := make(chan struct{})
	go func() { defer close(done); b.run(ctx) }()
	defer func() { cancel(); <-done }()
	deadline := time.After(2 * time.Second)
	for _, r := range results {
		select {
		case err := <-r:
			if err != nil {
				t.Fatal(err)
			}
		case <-deadline:
			t.Fatal("lost submission")
		}
	}
	store.mu.Lock()
	defer store.mu.Unlock()
	sum := 0
	if len(store.sizes) == 0 || store.sizes[0] != 4 {
		t.Fatalf("initial batches: %v", store.sizes)
	}
	for _, n := range store.sizes {
		if n < 1 || n > 8 {
			t.Fatalf("capacity exceeded: %d", n)
		}
		sum += n
	}
	if sum != total {
		t.Fatalf("dispatched %d want %d", sum, total)
	}
}

func TestPersistenceAcknowledgmentWinsCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for i := 0; i < 64; i++ {
		apply := make(chan error, 1)
		apply <- queue.ErrLeaseLost
		result, err := awaitPersistence(ctx, apply)
		if err != nil || !errors.Is(result, queue.ErrLeaseLost) {
			t.Fatalf("apply acknowledgment lost: result=%v err=%v", result, err)
		}
		advance := make(chan queue.AdvanceResult, 1)
		advance <- queue.AdvanceResult{Job: queue.Job{ID: "successor"}}
		next, err := awaitPersistence(ctx, advance)
		if err != nil || next.Job.ID != "successor" {
			t.Fatalf("advance acknowledgment lost: result=%v err=%v", next, err)
		}
	}
	if _, err := awaitPersistence(ctx, make(chan error, 1)); !errors.Is(err, context.Canceled) {
		t.Fatalf("unacknowledged cancellation: %v", err)
	}
}

func TestPersistenceResultsValidateCountAndOrder(t *testing.T) {
	calls := []applyCall{
		{advanced: make(chan queue.AdvanceResult, 1)},
		{advanced: make(chan queue.AdvanceResult, 1)},
	}
	convert := func(result queue.AdvanceResult) queue.AdvanceResult { return result }
	if !finishPersistenceResults(calls, []queue.AdvanceResult{{Job: queue.Job{ID: "untrusted"}}}, "invalid count", convert) {
		t.Fatal("invalid result count was accepted")
	}
	for _, call := range calls {
		result := <-call.advanced
		if result.Err == nil || result.Err.Error() != "invalid count" || result.Job.ID != "" {
			t.Fatalf("partial acknowledgment escaped: %+v", result)
		}
	}
	results := []queue.AdvanceResult{
		{Job: queue.Job{ID: "first"}},
		{Err: queue.ErrLeaseLost},
	}
	if !finishPersistenceResults(calls, results, "invalid count", convert) {
		t.Fatal("partial failure was not recorded")
	}
	if result := <-calls[0].advanced; result.Job.ID != "first" || result.Err != nil {
		t.Fatalf("first result: %+v", result)
	}
	if result := <-calls[1].advanced; !errors.Is(result.Err, queue.ErrLeaseLost) {
		t.Fatalf("second result: %+v", result)
	}
}

func TestOpportunisticApplyKeepsSparseCompletionsDirect(t *testing.T) {
	var worker Worker
	batcher := &applyBatcher{opportunistic: true}
	for _, want := range []persistenceMode{persistImmediately, persistImmediately, persistInBatch} {
		route, release := worker.selectPersistenceRoute(queue.Transition{Complete: true}, nil, nil, batcher)
		if route.mode != want {
			t.Fatalf("expected %v, got %v", want, route.mode)
		}
		defer release()
	}
	for _, transition := range []queue.Transition{
		{Complete: true, Effect: func(queue.Transaction) error { return nil }},
		{Wait: &queue.Wait{Key: "wait", Deadline: time.Now()}},
	} {
		route, release := worker.selectPersistenceRoute(transition, nil, nil, batcher)
		release()
		if route.mode != persistImmediately {
			t.Fatal("effectful or waiting job entered opportunistic batch")
		}
	}
}
