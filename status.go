package stepharbor

import (
	"context"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"stepharbor/src/queue"
	gormqueue "stepharbor/src/queue/gorm"
	redisqueue "stepharbor/src/queue/redis"
)

var ErrReplayUnsupported = errors.New("stepharbor: retry is supported only for BindTask")

// Status returns the durable job's metadata, including its last failure.
func (h *Handle[Q, R]) Status(ctx context.Context, id string) (queue.JobStatus, error) {
	if !validID(id) {
		return queue.JobStatus{}, errors.New("stepharbor: invalid logical ID")
	}
	ctx, end, err := h.app.begin(ctx)
	if err != nil {
		return queue.JobStatus{}, err
	}
	defer end()
	return h.inspect(ctx, h.JobID(id))
}

func (h *Handle[Q, R]) inspect(ctx context.Context, physicalID string) (queue.JobStatus, error) {
	s, err := h.app.backend.base.InspectJob(ctx, physicalID)
	if err != nil {
		return queue.JobStatus{}, err
	}
	if s.ID != physicalID || s.Version != h.version || !strings.HasPrefix(s.Kind, h.name+".") {
		return queue.JobStatus{}, errors.New("stepharbor: unexpected job identity")
	}
	return s, nil
}

// Retry deliberately replays a failed single-step task using the existing
// fenced recovery operation. It does not replay search or arbitrary graphs.
// Serialize operator requests; an ambiguous response requires reconciliation.
func (h *Handle[Q, R]) Retry(ctx context.Context, id string) error {
	if !h.retryable {
		return ErrReplayUnsupported
	}
	if !validID(id) {
		return errors.New("stepharbor: invalid logical ID")
	}
	ctx, end, err := h.app.begin(ctx)
	if err != nil {
		return err
	}
	defer end()
	physicalID := h.JobID(id)
	s, err := h.inspect(ctx, physicalID)
	if err != nil {
		return err
	}
	if s.State != queue.JobFailed {
		return queue.ErrJobNotFailed
	}
	err = h.app.backend.base.ReplayFailed(ctx, h.name+".run", h.version, physicalID, time.Now().UTC())
	if errors.Is(err, gormqueue.ErrJobNotFailed) || errors.Is(err, redisqueue.ErrJobNotFailed) {
		return errors.Join(queue.ErrJobNotFailed, err)
	}
	return err
}

var ErrCancelUnsupported = errors.New("stepharbor: cancellation is supported only for BindTask")

// Cancel revokes a standalone task's durable lease. External effects that
// have already happened cannot be undone. It does not cancel a join tree.
func (h *Handle[Q, R]) Cancel(ctx context.Context, id, reason string) error {
	if !h.retryable {
		return ErrCancelUnsupported
	}
	if !validID(id) || reason == "" || len(reason) > 2048 || !utf8.ValidString(reason) {
		return errors.New("stepharbor: invalid cancellation")
	}
	ctx, end, err := h.app.begin(ctx)
	if err != nil {
		return err
	}
	defer end()
	return h.app.backend.base.CancelTask(ctx, h.name+".run", h.version, h.JobID(id), reason)
}
