// Package search adapts iterative candidate search to durable workflows.
// It owns no workers, persistence, ranking algorithm or domain policy.
package search

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/liangyt123/stepharbor/src/codec"
	"github.com/liangyt123/stepharbor/src/orchestration"
	"github.com/liangyt123/stepharbor/src/workflow"
)

type Status string

const (
	Converged      Status = "converged"
	RoundLimit     Status = "round_limit"
	CandidateLimit Status = "candidate_limit"
	NoCandidates   Status = "no_candidates"
	TimedOut       Status = "timed_out"
)

// State is the durable search checkpoint. Data belongs to the caller.
// Pending holds only one bounded round of candidates. Prefer artifact refs
// to large candidate/evidence blobs. Round counts fully joined rounds;
// Issued counts all spawned evaluations, including failed ones.
type State[S, C any] struct {
	Data    S
	Round   int
	Issued  int
	Pending []C
	Group   orchestration.Group
	Status  Status
}

// Evaluation retains candidate identity in original generation order,
// including failures and cancellation. A failed value must not be scored.
type Evaluation[C, R any] struct {
	Candidate C
	Value     R
	Index     int
	Failed    bool
	Cancelled bool
	Error     string
}

type Limits struct {
	MaxRounds     int
	MaxPerRound   int
	MaxCandidates int
	RoundTimeout  time.Duration
}

// Strategy callbacks are replayable and must not perform non-idempotent
// external effects. Generate must honor limit; Update may reuse rank/matching
// and controls domain-specific search memory and convergence.
type Strategy[S, C, R any] struct {
	Generate func(context.Context, S, int) ([]C, error)
	Update   func(context.Context, S, []Evaluation[C, R]) (S, error)
	Stop     func(S) bool
}

// Next returns the terminal status or the maximum candidates for the next
// round. Callers own the checkpoint and must supply valid counters.
func (l Limits) Next(round, issued int, converged bool) (int, Status) {
	switch {
	case converged:
		return 0, Converged
	case round >= l.MaxRounds:
		return 0, RoundLimit
	case issued >= l.MaxCandidates:
		return 0, CandidateLimit
	default:
		return min(l.MaxPerRound, l.MaxCandidates-issued), ""
	}
}

// Candidates enforces the same bounded generation contract for joined
// workflows and native DAG rounds. NoCandidates is a normal empty result.
func (s Strategy[S, C, R]) Candidates(ctx context.Context, state S, limit int) ([]C, error) {
	candidates, err := s.Generate(ctx, state, limit)
	if err == nil && len(candidates) > limit {
		return nil, errors.New("search: candidate limit exceeded")
	}
	return candidates, err
}

// Build creates a parent workflow around an arbitrary child workflow.
// The child may execute multiple durable steps or external async operations.
// Child workers must use the backend's join-aware ChildStore. No worker is
// occupied while the parent waits. The same backend transaction domain must
// own the parent wait, children and join receipts.
func Build[S, C, R any](name, version string, limits Limits, strategy Strategy[S, C, R], child *workflow.Plan[C, R], backend orchestration.JoinReader) (*workflow.Plan[State[S, C], State[S, C]], error) {
	return build(name, version, limits, strategy, child, backend, false)
}

// BuildFanOut uses the same durable round engine, finishing directly after a
// successful join instead of advancing to another round checkpoint.
func BuildFanOut[S, C, R any](name, version string, limits Limits, strategy Strategy[S, C, R], child *workflow.Plan[C, R], backend orchestration.JoinReader) (*workflow.Plan[State[S, C], State[S, C]], error) {
	return build(name, version, limits, strategy, child, backend, true)
}

func build[S, C, R any](name, version string, limits Limits, strategy Strategy[S, C, R], child *workflow.Plan[C, R], backend orchestration.JoinReader, singleRound bool) (*workflow.Plan[State[S, C], State[S, C]], error) {
	if child == nil || backend == nil || strategy.Generate == nil || strategy.Update == nil || strategy.Stop == nil ||
		limits.MaxRounds < 1 || limits.MaxPerRound < 1 || limits.MaxPerRound > orchestration.MaxChildren || limits.MaxCandidates < 1 || limits.RoundTimeout <= 0 {
		return nil, errors.New("search: invalid strategy or limits")
	}
	if name == child.Name() {
		return nil, errors.New("search: parent and child need distinct workflow names")
	}
	if !orchestration.SupportsSpawn(backend) {
		return nil, errors.New("search: unsupported spawn backend")
	}
	type checkpoint = State[S, C]
	finish := func(s checkpoint, status Status) workflow.Outcome[checkpoint] {
		s.Status = status
		return workflow.Complete(s)
	}
	round := func(ctx context.Context, info workflow.StepContext, s checkpoint) (workflow.Outcome[checkpoint], error) {
		var zero workflow.Outcome[checkpoint]
		if s.Round < 0 || s.Issued < 0 || s.Round > limits.MaxRounds || s.Issued > limits.MaxCandidates || s.Status != "" {
			return zero, errors.New("search: invalid checkpoint")
		}
		if info.WaitKey != "" {
			if info.WaitKey != s.Group.Key() || s.Group.ParentID != info.JobID || len(s.Pending) == 0 {
				return zero, errors.New("search: wait/checkpoint mismatch")
			}
			if info.TimedOut {
				// Preserve the pending group for caller-directed reconciliation.
				// Timeout does not imply that external execution has stopped.
				return finish(s, TimedOut), nil
			}
			if !info.HasEvent {
				return zero, errors.New("search: missing join event")
			}
			rows, err := backend.Results(ctx, s.Group)
			if err != nil {
				return zero, err
			}
			if len(rows) != len(s.Pending) {
				return zero, errors.New("search: incomplete join")
			}
			values := make([]Evaluation[C, R], len(rows))
			for i, row := range rows {
				if row.Index != i || row.ID != s.Group.ChildID(i) {
					return zero, errors.New("search: receipt order mismatch")
				}
				e := Evaluation[C, R]{Candidate: s.Pending[i], Index: i, Failed: row.Failed, Cancelled: row.Cancelled, Error: row.Error}
				if !e.Failed && !e.Cancelled {
					if err := codec.UnmarshalRecord(row.Payload, &e.Value); err != nil {
						return zero, fmt.Errorf("search: decode evaluation %d: %w", i, err)
					}
				}
				values[i] = e
			}
			data, err := strategy.Update(ctx, s.Data, values)
			if err != nil {
				return zero, err
			}
			s.Data = data
			s.Round++
			s.Pending = nil
			if singleRound {
				return finish(s, Converged), nil
			}
			// A durable Next boundary increments Generation before the next spawn.
			// It prevents group identity reuse and checkpoints the updated state.
			return workflow.GoTo(s, "round"), nil
		}
		if len(s.Pending) != 0 {
			return zero, errors.New("search: pending candidates without wait")
		}
		limit, status := limits.Next(s.Round, s.Issued, strategy.Stop(s.Data))
		if status != "" {
			return finish(s, status), nil
		}
		candidates, err := strategy.Candidates(ctx, s.Data, limit)
		if err != nil {
			return zero, err
		}
		if len(candidates) == 0 {
			return finish(s, NoCandidates), nil
		}
		now := time.Now().UTC()
		group := orchestration.NewGroup(info.JobID, info.Generation, info.ReplayCount, now.Add(limits.RoundTimeout))
		s.Group = group
		s.Pending = candidates
		s.Issued += len(candidates)
		return orchestration.SpawnWait(ctx, backend, group, info.Subject, now, s, child, candidates)
	}
	return workflow.Build(workflow.Spec[checkpoint, checkpoint]{
		Name: name, Version: version, Start: "round", Result: func(s checkpoint) checkpoint { return s },
		Steps: map[string]workflow.Step[checkpoint]{"round": {Next: []string{"round"}, Run: round}},
	})
}
