// Package faulttest provides deterministic, test-only queue fault injection.
package faulttest

import (
	"context"
	"sync"
	"time"

	"github.com/liangyt123/stepharbor/src/queue"
)

type Operation string

const (
	Claim      Operation = "claim"
	Renew      Operation = "renew"
	Apply      Operation = "apply"
	Retry      Operation = "retry"
	Fail       Operation = "fail"
	AfterApply Operation = "after-apply"
)

// Fault is consumed once, before forwarding an operation. A nil Err
// allows a delay-only fault. JobID is optional; Claim has no job ID.
type Fault struct {
	JobID string
	Delay time.Duration
	Err   error
}

type Stats struct {
	Calls    int
	Injected int
}

// Store deliberately exposes only the mandatory queue.Store contract.
// Optional batching and continuation paths require separate wrappers;
// exposing them implicitly would let calls bypass injection.
type Store struct {
	queue.Store
	mu    sync.Mutex
	rules map[Operation][]Fault
	stats map[Operation]Stats
}

func New(base queue.Store) *Store {
	return &Store{Store: base, rules: make(map[Operation][]Fault), stats: make(map[Operation]Stats)}
}

// Add appends a finite sequence of faults, consumed in matching order.
func (s *Store) Add(op Operation, faults ...Fault) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.rules[op] = append(s.rules[op], faults...)
}

func (s *Store) Stats(op Operation) Stats {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.stats[op]
}

func (s *Store) before(ctx context.Context, op Operation, id string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s.mu.Lock()
	stats := s.stats[op]
	stats.Calls++
	var fault Fault
	for i, rule := range s.rules[op] {
		if rule.JobID == "" || rule.JobID == id {
			fault = rule
			s.rules[op] = append(s.rules[op][:i], s.rules[op][i+1:]...)
			stats.Injected++
			break
		}
	}
	s.stats[op] = stats
	s.mu.Unlock()
	if fault.Delay > 0 {
		timer := time.NewTimer(fault.Delay)
		defer timer.Stop()
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-timer.C:
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return fault.Err
}

func (s *Store) Claim(ctx context.Context, kind, version string, limit int, lease time.Duration) ([]queue.Job, error) {
	if err := s.before(ctx, Claim, ""); err != nil {
		return nil, err
	}
	return s.Store.Claim(ctx, kind, version, limit, lease)
}

func (s *Store) Renew(ctx context.Context, job queue.Job, lease time.Duration) error {
	if err := s.before(ctx, Renew, job.ID); err != nil {
		return err
	}
	return s.Store.Renew(ctx, job, lease)
}

func (s *Store) Apply(ctx context.Context, job queue.Job, tr queue.Transition) error {
	if err := s.before(ctx, Apply, job.ID); err != nil {
		return err
	}
	if err := s.Store.Apply(ctx, job, tr); err != nil {
		return err
	}
	return s.before(ctx, AfterApply, job.ID)
}

func (s *Store) Retry(ctx context.Context, job queue.Job, ready time.Time, cause error) error {
	if err := s.before(ctx, Retry, job.ID); err != nil {
		return err
	}
	return s.Store.Retry(ctx, job, ready, cause)
}

func (s *Store) Fail(ctx context.Context, job queue.Job, cause error) error {
	if err := s.before(ctx, Fail, job.ID); err != nil {
		return err
	}
	return s.Store.Fail(ctx, job, cause)
}

var _ queue.Store = (*Store)(nil)
