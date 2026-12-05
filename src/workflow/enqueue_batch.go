package workflow

import (
	"context"
	"errors"
	"time"

	"stepharbor/src/queue"
)

// Submission is a typed initial workflow checkpoint.
type Submission[S any] struct {
	ID, Subject string
	State       S
	ReadyAt     time.Time
}

// EnqueueBatch stages initial checkpoints in the caller's transaction.
// Adapters without a bulk API keep the same transactional Enqueue semantics.
func (p *Plan[S, R]) EnqueueBatch(ctx context.Context, store queue.Store, tx queue.Transaction, submissions []Submission[S]) error {
	if store == nil || tx == nil {
		return errors.New("workflow: store and transaction are required")
	}
	jobs := make([]queue.Job, 0, len(submissions))
	for _, item := range submissions {
		if err := ctx.Err(); err != nil {
			return err
		}
		if item.ID == "" || item.Subject == "" || item.ReadyAt.IsZero() {
			return errors.New("workflow: id, subject and ready time are required")
		}
		payload, err := p.encoding.Marshal(item.State)
		if err != nil {
			return err
		}
		job := queue.Job{ID: item.ID, Kind: p.Kind(p.start), Version: p.version, Subject: item.Subject, Payload: payload, ReadyAt: item.ReadyAt}
		if p.propagator != nil {
			carrier := p.propagator.Inject(ctx)
			job.TraceParent, job.TraceState = carrier.TraceParent, carrier.TraceState
		}
		jobs = append(jobs, job)
	}
	if batch, ok := store.(queue.BatchEnqueuer); ok {
		return batch.EnqueueBatch(ctx, tx, jobs)
	}
	for _, job := range jobs {
		if err := store.Enqueue(ctx, tx, job); err != nil {
			return err
		}
	}
	return nil
}
