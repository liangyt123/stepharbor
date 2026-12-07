// Package recovery defines retry decisions for failed durable operations.
package recovery

import (
	"context"
	"errors"
	"math"
	"time"

	"github.com/liangyt123/stepharbor/src/queue"
)

// Policy classifies terminal errors and bounds retry delay and attempts.
type Policy struct {
	MaxAttempts int
	BaseDelay   time.Duration
	MaxDelay    time.Duration
	Permanent   func(error) bool
	Delay       func(attempt int, err error) time.Duration
}

// permanentError preserves the original cause while marking it terminal.
type permanentError struct{ error }

func (e permanentError) Unwrap() error { return e.error }

// Permanent marks a deterministic business failure as non-retryable.
// A nil cause remains nil. Errors can be wrapped without losing the mark.
func Permanent(err error) error {
	if err == nil {
		return nil
	}
	return permanentError{err}
}

// IsPermanent reports whether any wrapped cause was marked permanent.
func IsPermanent(err error) bool {
	var marked permanentError
	return errors.As(err, &marked)
}

type Decision struct {
	RetryAt time.Time
	Fail    bool
}

func (p Policy) Normalized() Policy {
	if p.MaxAttempts == 0 {
		p.MaxAttempts = 3
	}
	if p.BaseDelay == 0 {
		p.BaseDelay = time.Second
	}
	if p.MaxDelay == 0 {
		p.MaxDelay = time.Minute
	}
	return p
}

func (p Policy) Validate() error {
	p = p.Normalized()
	if p.MaxAttempts < 1 || p.BaseDelay <= 0 || p.MaxDelay < p.BaseDelay {
		return errors.New("recovery: invalid retry policy")
	}
	return nil
}

// Decide returns a terminal failure or the next retry time. attempt is the
// current claimed attempt number, starting at one.
func (p Policy) Decide(attempt int, cause error, now time.Time) Decision {
	p = p.Normalized()
	if cause == nil || IsPermanent(cause) || attempt >= p.MaxAttempts || p.Permanent != nil && p.Permanent(cause) {
		return Decision{Fail: true}
	}
	delay := time.Duration(0)
	if p.Delay != nil {
		delay = p.Delay(attempt, cause)
	} else {
		shift := min(max(attempt-1, 0), 30)
		delay = time.Duration(math.Min(float64(p.MaxDelay), float64(p.BaseDelay)*math.Pow(2, float64(shift))))
	}
	if delay <= 0 {
		return Decision{Fail: true}
	}
	if delay > p.MaxDelay {
		delay = p.MaxDelay
	}
	return Decision{RetryAt: now.Add(delay)}
}

// Manager provides an operator-facing failed-job page and replay operation.
type Manager struct {
	Store   queue.RecoveryStore
	Kind    string
	Version string
}

func (m Manager) Failed(ctx context.Context, afterID string, limit int) ([]queue.Job, error) {
	if m.Store == nil || m.Kind == "" || m.Version == "" {
		return nil, errors.New("recovery: store, kind, and version are required")
	}
	return m.Store.Failed(ctx, m.Kind, m.Version, afterID, limit)
}

func (m Manager) Replay(ctx context.Context, jobID string) error {
	if m.Store == nil || m.Kind == "" || m.Version == "" || jobID == "" {
		return errors.New("recovery: store, kind, version, and job ID are required")
	}
	return m.Store.ReplayFailed(ctx, m.Kind, m.Version, jobID, time.Now().UTC())
}
