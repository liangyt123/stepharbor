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
	if err := s.validateContinuation(lease); err != nil {
		return queue.Job{}, err
	}
	if err := validateAdvance(job, change); err != nil {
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
		set, args := advanceAssignment(change.Next, change.Payload, change.KeepPayload, now, until)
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
		next = successor(queue.ApplyItem{Job: job, Transition: change}, now, lease)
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

// The single-row and bulk paths must agree on the new durable lease,
// generation, and checkpoint. Only the SQL value expressions differ.
func advanceAssignment(kind, payload any, keep bool, now, until time.Time) (string, []any) {
	set := "state = ?, kind = ?, ready_at = ?, lease_until = ?, attempt = 1, fence = fence + 2, generation = generation + 1, last_error = ?, wait_key = ?, wait_until = NULL"
	args := []any{"running", kind, now, until, "", ""}
	if !keep {
		set += ", payload = ?"
		args = append(args, payload)
	}
	return set, args
}

func (s Store) validateContinuation(lease time.Duration) error {
	if !s.SupportsContinuation() || lease < time.Millisecond || lease > 24*time.Hour {
		return errors.New("queue gorm: invalid continuation")
	}
	return nil
}

func validateAdvance(job queue.Job, change queue.Transition) error {
	if job.ID == "" || job.Fence == 0 || change.Next == "" {
		return errors.New("queue gorm: invalid continuation")
	}
	return change.Validate()
}
