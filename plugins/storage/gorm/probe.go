package gorm

import (
	"context"
	"errors"
	"time"

	"github.com/liangyt123/stepharbor/src/queue"
)

var _ queue.ReadyProbe = Store{}

// HasReady avoids an explicit transaction and full checkpoint read while
// idle. A positive answer is only a hint: Claim still locks and fences.
func (s Store) HasReady(ctx context.Context, kind, version string) (bool, error) {
	if s.DB == nil || kind == "" || version == "" {
		return false, errors.New("queue gorm: invalid ready probe")
	}
	t, err := s.names()
	if err != nil {
		return false, err
	}
	now := time.Now().UTC()
	predicate, arg := kindPredicate(kind)
	var rows []struct{ ID string }
	err = s.DB.WithContext(ctx).Table(t.Jobs).Select("id").
		Where(predicate+" AND version = ? AND ((state = ? AND ready_at <= ?) OR (state = ? AND lease_until <= ?))", arg, version, "ready", now, "running", now).
		Limit(1).Find(&rows).Error
	return len(rows) > 0, err
}
