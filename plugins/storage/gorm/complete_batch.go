package gorm

import (
	"context"
	"errors"
	"github.com/liangyt123/stepharbor/src/queue"
)

// CompleteBatchWithEffect commits a bounded group of distinct terminal jobs
// and one aggregate effect atomically. The effect sees only successfully
// fenced items, in input order. It must never perform external I/O.
// On an unknown transaction/commit outcome, do not retry automatically.
func (s Store) CompleteBatchWithEffect(ctx context.Context, items []queue.ApplyItem, effect func(queue.Transaction, []queue.ApplyItem) error) []error {
	out := make([]error, len(items))
	fail := func(err error) []error {
		for i := range out {
			out[i] = err
		}
		return out
	}
	if s.DB == nil || effect == nil || len(items) > 32 || s.EnableOutbox {
		return fail(errors.New("queue gorm: invalid aggregate completion"))
	}
	if len(items) == 0 {
		return out
	}
	t, err := s.names()
	if err != nil {
		return fail(err)
	}
	ids := make([]int, 0, len(items))
	seen := make(map[string]bool, len(items))
	for i, item := range items {
		if item.Job.ID == "" || item.Job.Fence == 0 || !item.Transition.Complete || item.Transition.Effect != nil || item.Transition.Spawn != nil || seen[item.Job.ID] {
			return fail(errors.New("queue gorm: aggregate completion requires distinct plain terminal jobs"))
		}
		if err := item.Transition.Validate(); err != nil {
			return fail(err)
		}
		seen[item.Job.ID] = true
		ids = append(ids, i)
	}
	// Use the same transaction, lock ordering, fence fallback and
	// post-commit notification path as ordinary queue.ApplyBatch.
	s.applyChunkWithEffect(ctx, t, items, ids, out, effect)
	s.Wakeup.NotifyApplied(items, out)
	return out
}
