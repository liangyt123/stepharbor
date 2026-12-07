package faulttest

import (
	"context"
	"time"

	"github.com/liangyt123/stepharbor/src/queue"
)

const (
	ApplyBatch   Operation = "apply-batch"
	Advance      Operation = "advance"
	AdvanceBatch Operation = "advance-batch"
)

// BatchStore enables only capabilities explicitly required by a test.
// Its constructor rejects incompatible stores via type assertions.
type BatchStore struct {
	*Store
	base queue.BatchApplier
}

func NewBatch(base queue.Store) (*BatchStore, bool) {
	batch, ok := base.(queue.BatchApplier)
	if !ok {
		return nil, false
	}
	return &BatchStore{Store: New(base), base: batch}, true
}

func (s *BatchStore) ApplyBatch(ctx context.Context, items []queue.ApplyItem) []error {
	if err := s.before(ctx, ApplyBatch, ""); err != nil {
		out := make([]error, len(items))
		for i := range out {
			out[i] = err
		}
		return out
	}
	return s.base.ApplyBatch(ctx, items)
}

// ContinuationStore adds the optional durable advancement interfaces.
type ContinuationStore struct {
	*BatchStore
	base  queue.ContinuationStore
	batch queue.BatchAdvancer
}

func NewContinuation(base queue.Store) (*ContinuationStore, bool) {
	wrapped, ok := NewBatch(base)
	if !ok {
		return nil, false
	}
	next, ok := base.(queue.ContinuationStore)
	if !ok || !next.SupportsContinuation() {
		return nil, false
	}
	batch, ok := base.(queue.BatchAdvancer)
	if !ok {
		return nil, false
	}
	return &ContinuationStore{BatchStore: wrapped, base: next, batch: batch}, true
}

func (s *ContinuationStore) SupportsContinuation() bool {
	return s.base.SupportsContinuation()
}

func (s *ContinuationStore) Advance(ctx context.Context, job queue.Job, tr queue.Transition, lease time.Duration) (queue.Job, error) {
	if err := s.before(ctx, Advance, job.ID); err != nil {
		return queue.Job{}, err
	}
	return s.base.Advance(ctx, job, tr, lease)
}

func (s *ContinuationStore) AdvanceBatch(ctx context.Context, items []queue.ApplyItem, lease time.Duration) []queue.AdvanceResult {
	if err := s.before(ctx, AdvanceBatch, ""); err != nil {
		out := make([]queue.AdvanceResult, len(items))
		for i := range out {
			out[i].Err = err
		}
		return out
	}
	return s.batch.AdvanceBatch(ctx, items, lease)
}
