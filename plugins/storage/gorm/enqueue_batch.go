package gorm

import (
	"context"
	"errors"

	"github.com/liangyt123/stepharbor/src/queue"
)

func validateJob(job queue.Job) error {
	if job.ID == "" || len(job.ID) > 128 || job.Kind == "" || len(job.Kind) > 255 || job.Version == "" || len(job.Version) > 128 || job.Subject == "" || len(job.Subject) > 255 || len(job.TraceParent) > 128 || len(job.TraceState) > 512 || job.ReadyAt.IsZero() {
		return errors.New("queue gorm: invalid job")
	}
	return nil
}

// EnqueueBatch validates the whole input before issuing SQL. Bounded multi-row
// INSERTs use the same caller-owned transaction and schema as single Enqueue.
// Thirty-two rows keep parameter counts below conservative SQLite limits.
func (s Store) EnqueueBatch(ctx context.Context, transaction queue.Transaction, jobs []queue.Job) error {
	tx, err := gormTx(transaction)
	if err != nil {
		return err
	}
	t, err := s.names()
	if err != nil {
		return err
	}
	for _, job := range jobs {
		if err := validateJob(job); err != nil {
			return err
		}
	}
	tx = tx.WithContext(ctx)
	for start := 0; start < len(jobs); start += 32 {
		end := min(start+32, len(jobs))
		rows := make([]jobRow, 0, end-start)
		var outbox []outboxRow
		if s.EnableOutbox {
			outbox = make([]outboxRow, 0, end-start)
		}
		for _, job := range jobs[start:end] {
			job.ReadyAt = job.ReadyAt.UTC()
			rows = append(rows, *jobToRow(job))
			if s.EnableOutbox {
				outbox = append(outbox, outboxRow{JobID: job.ID, Kind: job.Kind, Version: job.Version, AvailableAt: job.ReadyAt})
			}
		}
		if err := tx.Table(t.Jobs).Create(&rows).Error; err != nil {
			return err
		}
		if len(outbox) > 0 {
			if err := tx.Table(t.Outbox).Create(&outbox).Error; err != nil {
				return err
			}
		}
	}
	return nil
}
