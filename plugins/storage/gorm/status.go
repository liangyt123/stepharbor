package gorm

import (
	"context"
	"errors"

	"gorm.io/gorm"

	"github.com/liangyt123/stepharbor/src/queue"
)

var _ queue.JobInspector = Store{}

func (s Store) InspectJob(ctx context.Context, id string) (queue.JobStatus, error) {
	var zero queue.JobStatus
	if s.DB == nil || id == "" || len(id) > 128 {
		return zero, errors.New("queue gorm: invalid job inspection")
	}
	t, err := s.names()
	if err != nil {
		return zero, err
	}
	var row jobRow
	err = s.DB.WithContext(ctx).Table(t.Jobs).
		Select("id", "kind", "version", "state", "attempt", "replay_count", "generation", "last_error", "ready_at", "lease_until", "wait_key", "wait_until").
		Where("id = ?", id).Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return zero, queue.ErrJobNotFound
	}
	if err != nil {
		return zero, err
	}
	j := rowToJob(row)
	return queue.JobStatus{ID: j.ID, Kind: j.Kind, Version: j.Version, State: queue.JobState(row.State), Attempt: j.Attempt, ReplayCount: j.ReplayCount, Generation: j.Generation, LastError: row.LastError, ReadyAt: j.ReadyAt, LeaseUntil: j.LeaseUntil, WaitKey: j.WaitKey, WaitUntil: j.WaitUntil}, nil
}
