package workflow

import (
	"context"
	"errors"
	"time"

	"github.com/liangyt123/stepharbor/src/queue"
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
		job, err := p.NewJob(ctx, item.ID, item.Subject, item.State, item.ReadyAt)
		if err != nil {
			return err
		}
		jobs = append(jobs, job)
	}
	return queue.EnqueueJobs(ctx, store, tx, jobs)
}
