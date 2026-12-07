package stepharbor

import (
	"context"
	"errors"
	"time"

	"gorm.io/gorm"

	"github.com/liangyt123/stepharbor/src/queue"
)

// SubmitSQL commits database-only business writes and a typed initial job in
// the same GORM transaction. The callback must use only the supplied tx;
// it must not commit, call the application, or perform external effects.
// A callback error or duplicate queue ID rolls back all writes. This method
// does not silently deduplicate business requests; the caller owns identity
// conflict handling. Unsupported transaction types fail before invoking write.
func (h *Handle[Q, R]) SubmitSQL(ctx context.Context, id string, input Q, write func(*gorm.DB) error) error {
	if !validID(id) || write == nil {
		return errors.New("stepharbor: logical ID and SQL write are required")
	}
	ctx, end, err := h.app.begin(ctx)
	if err != nil {
		return err
	}
	defer end()
	job, err := h.newJob(ctx, h.JobID(id), input, time.Now().UTC())
	if err != nil {
		return err
	}
	base := h.app.backend.base
	return base.Transact(ctx, func(tx queue.Transaction) error {
		db, ok := tx.(*gorm.DB)
		if !ok || db == nil {
			return errors.New("stepharbor: SQL submission requires a GORM transaction")
		}
		if err := write(db); err != nil {
			return err
		}
		return base.Enqueue(ctx, tx, job)
	})
}
