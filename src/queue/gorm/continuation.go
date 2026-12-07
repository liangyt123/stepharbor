package gorm

import (
	"context"
	"errors"
	"time"

	"gorm.io/gorm"

	"github.com/liangyt123/stepharbor/src/queue"
)

// SupportsContinuation is false for outbox stores: downstream dispatch
// remains governed by the ordinary queue/outbox contract.
func (s Store) SupportsContinuation() bool { return !s.EnableOutbox && s.DB != nil }

// Advance is equivalent to applying Next and immediately claiming that same
// checkpoint, without releasing the lease in between. It keeps every durable
// checkpoint, including effects. It does not fuse externally visible actions.
func (s Store) Advance(ctx context.Context, job queue.Job, change queue.Transition, lease time.Duration) (queue.Job, error) {
	if !s.SupportsContinuation() || job.ID == "" || job.Fence == 0 || lease < time.Millisecond || lease > 24*time.Hour || change.Next == "" {
		return queue.Job{}, errors.New("queue gorm: invalid continuation")
	}
	if err := change.Validate(); err != nil {
		return queue.Job{}, err
	}
	t, err := s.names()
	if err != nil {
		return queue.Job{}, err
	}
	var next queue.Job
	advance := func(tx *gorm.DB) error {
		now := time.Now().UTC()
		until := now.Add(lease)
		set := "state = ?, kind = ?, ready_at = ?, lease_until = ?, attempt = 1, fence = fence + 2, generation = generation + 1, last_error = ?, wait_key = ?, wait_until = NULL"
		args := []any{"running", change.Next, now, until, "", ""}
		if !change.KeepPayload {
			set += ", payload = ?"
			args = append(args, change.Payload)
		}
		rows, err := fencedUpdate(tx, t.Jobs, set, args, job, now)
		if err != nil {
			return err
		}
		if rows != 1 {
			return queue.ErrLeaseLost
		}
		if change.Effect != nil {
			if err := change.Effect(tx); err != nil {
				return err
			}
		}
		next = job
		next.Kind = change.Next
		if !change.KeepPayload {
			next.Payload = change.Payload
		}
		next.ReadyAt, next.LeaseUntil = now, until
		next.Fence += 2
		next.Generation++
		next.Attempt = 1
		next.WaitKey, next.WaitUntil = "", time.Time{}
		return nil
	}
	if change.Effect == nil {
		// A single conditional UPDATE is atomic in autocommit mode.
		err = advance(s.DB.WithContext(ctx).Session(&gorm.Session{SkipDefaultTransaction: true}))
	} else {
		err = s.DB.WithContext(ctx).Transaction(advance)
	}
	if err != nil {
		return queue.Job{}, err
	}
	return next, nil
}
