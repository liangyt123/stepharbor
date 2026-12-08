package worker

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/liangyt123/stepharbor/src/queue"
	"github.com/liangyt123/stepharbor/src/scheduler"
)

type laneStore struct {
	queue.Store
	next   atomic.Int64
	done   atomic.Int64
	active atomic.Int64
	peak   atomic.Int64
}

func (s *laneStore) enter() func() {
	n := s.active.Add(1)
	for old := s.peak.Load(); n > old; old = s.peak.Load() {
		if s.peak.CompareAndSwap(old, n) {
			break
		}
	}
	time.Sleep(time.Millisecond)
	return func() { s.active.Add(-1) }
}
func (s *laneStore) Claim(_ context.Context, _, _ string, limit int, _ time.Duration) ([]queue.Job, error) {
	defer s.enter()()
	var jobs []queue.Job
	for len(jobs) < limit {
		id := s.next.Add(1)
		if id > 12 {
			break
		}
		jobs = append(jobs, queue.Job{ID: string(rune('a' + id)), Kind: "lane", Fence: 1, Attempt: 1})
	}
	return jobs, nil
}
func (s *laneStore) Apply(_ context.Context, _ queue.Job, _ queue.Transition) error {
	defer s.enter()()
	s.done.Add(1)
	return nil
}
func (s *laneStore) ApplyBatch(_ context.Context, items []queue.ApplyItem) []error {
	defer s.enter()()
	s.done.Add(int64(len(items)))
	return make([]error, len(items))
}
func (s *laneStore) Renew(context.Context, queue.Job, time.Duration) error { return nil }

func TestWorkerDatabaseLaneDoesNotBlockBatchCollection(t *testing.T) {
	for _, batch := range []int{1, 4} {
		store := &laneStore{}
		res := scheduler.NewResources(scheduler.ResourceConfig{CPUSlots: 2, LiveSlots: 8, DatabaseSlots: 1})
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		w, err := New(Config{Store: store, Resources: res, Kind: "lane", Version: "1", Concurrency: 4,
			Handler: func(context.Context, queue.Job) (queue.Transition, error) {
				return queue.Transition{Complete: true}, nil
			}, Persistence: PersistencePolicy{ApplyBatch: batch, AdaptiveApply: true},
		})
		if err != nil {
			cancel()
			t.Fatal(err)
		}
		done := make(chan struct{})
		go func() { defer close(done); w.Run(ctx) }()
		for store.done.Load() < 12 && ctx.Err() == nil {
			time.Sleep(time.Millisecond)
		}
		cancel()
		<-done
		if store.done.Load() != 12 || store.peak.Load() != 1 {
			t.Fatalf("batch=%d completed=%d peak=%d", batch, store.done.Load(), store.peak.Load())
		}
		stats := res.Stats()
		if stats.DatabaseCalls == 0 || stats.DatabaseUsed != 0 || stats.LiveUsed != 0 || stats.CPUUsed != 0 {
			t.Fatalf("resource accounting: %+v", stats)
		}
	}
}
