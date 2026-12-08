package stepharbor

import (
	"context"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/liangyt123/stepharbor/src/queue"
)

const MaxSubmitBatch = 128

// Submission is a logical task ID and its typed input.
type Submission[Q any] struct {
	ID    string
	Input Q
}

// SubmitBatch commits all jobs in one transaction. Duplicate IDs reject the
// entire batch. The bound limits staging memory and transaction size.
func (h *Handle[Q, R]) SubmitBatch(ctx context.Context, items []Submission[Q], options ...TransactionWrite) error {
	effect, err := submissionEffect(options)
	if err != nil {
		return err
	}
	if len(items) == 0 || len(items) > MaxSubmitBatch {
		return errors.New("stepharbor: invalid batch size")
	}
	ctx, end, err := h.app.begin(ctx)
	if err != nil {
		return err
	}
	defer end()
	jobs := make([]queue.Job, 0, len(items))
	seen := make(map[string]bool, len(items))
	readyAt := time.Now().UTC()
	for _, item := range items {
		if err := ctx.Err(); err != nil {
			return err
		}
		if !validID(item.ID) || seen[item.ID] {
			return errors.New("stepharbor: invalid or duplicate logical ID")
		}
		seen[item.ID] = true
		job, err := h.newJob(ctx, h.JobID(item.ID), item.Input, readyAt)
		if err != nil {
			return err
		}
		jobs = append(jobs, job)
	}
	base := h.app.backend.base
	return base.Transact(ctx, func(tx queue.Transaction) error {
		if effect != nil {
			if err := effect(tx); err != nil {
				return err
			}
		}
		return queue.EnqueueJobs(ctx, base, tx, jobs)
	})
}

// Signal delivers an external callback to a logical job ID. Pass the key
// issued by its workflow. Existing inbox rules govern duplicates and expiry.
// Internal join notifications cannot be sent through this public endpoint.
func (h *Handle[Q, R]) Signal(ctx context.Context, id, key string, payload []byte) error {
	if !validID(id) || key == "" || len(key) > 255 || !utf8.ValidString(key) || strings.HasPrefix(key, "join:") {
		return errors.New("stepharbor: invalid callback identity")
	}
	ctx, end, err := h.app.beginOperation(ctx, true)
	if err != nil {
		return err
	}
	defer end()
	base := h.app.backend.base
	return base.Transact(ctx, func(tx queue.Transaction) error { return base.EmitEvent(ctx, tx, h.JobID(id), key, payload) })
}
