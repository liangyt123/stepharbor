package queue

import "context"

// EnqueueJobs stages jobs in the caller's transaction. A native bulk
// adapter is preferred; otherwise the same transaction stages each job.
// The caller must return an error from Transact to roll back the batch.
func EnqueueJobs(ctx context.Context, store Store, tx Transaction, jobs []Job) error {
	if len(jobs) == 0 {
		return nil
	}
	if batch, ok := store.(BatchEnqueuer); ok {
		return batch.EnqueueBatch(ctx, tx, jobs)
	}
	for _, job := range jobs {
		if err := store.Enqueue(ctx, tx, job); err != nil {
			return err
		}
	}
	return nil
}
