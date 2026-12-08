package workflow

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/liangyt123/stepharbor/src/codec"
	"github.com/liangyt123/stepharbor/src/queue"
	"github.com/liangyt123/stepharbor/src/worker"
)

func (p *Plan[S, R]) Kind(step string) string { return p.name + "." + step }

// Enqueue adds a workflow's initial checkpoint inside the adapter's
// transaction. The application may write its request row in the same callback.
func (p *Plan[S, R]) Enqueue(ctx context.Context, store queue.Store, tx queue.Transaction, id, subject string, state S, readyAt time.Time) error {
	if store == nil || tx == nil {
		return errors.New("workflow: store and transaction are required")
	}
	job, err := p.NewJob(ctx, id, subject, state, readyAt)
	if err != nil {
		return err
	}
	return store.Enqueue(ctx, tx, job)
}

// NewJob prepares a typed initial checkpoint without performing I/O.
// It can be enlisted in an adapter's atomic dynamic fan-out transaction.
func (p *Plan[S, R]) NewJob(ctx context.Context, id, subject string, state S, readyAt time.Time) (queue.Job, error) {
	if id == "" || subject == "" || readyAt.IsZero() {
		return queue.Job{}, errors.New("workflow: id, subject and ready time are required")
	}
	payload, err := p.encoding.Marshal(state)
	if err != nil {
		return queue.Job{}, err
	}
	job := queue.Job{ID: id, Kind: p.Kind(p.start), Version: p.version, Subject: subject, Payload: payload, ReadyAt: readyAt}
	if p.propagator != nil {
		carrier := p.propagator.Inject(ctx)
		job.TraceParent, job.TraceState = carrier.TraceParent, carrier.TraceState
	}
	return job, nil
}

func (p *Plan[S, R]) LoadResult(ctx context.Context, store queue.ResultReader, jobID string) (R, error) {
	var result R
	if store == nil {
		return result, errors.New("workflow: result reader is required")
	}
	err := store.LoadResult(ctx, jobID, &result)
	return result, err
}

// Handler adapts the typed graph to the generic durable worker. Async plans
// require a durable event inbox from the same store transaction domain.
func (p *Plan[S, R]) Handler(events queue.Events) (worker.Handler, error) {
	return p.handler(events, nil)
}

// A single-use candidate scoped to one worker continuation window. It is
// only consumed by a matching durable successor; there is no global cache.
type localState[S any] struct {
	valid             bool
	id, kind, version string
	generation        uint64
	replay            int
	payload           []byte
	state             S
}

func (p *Plan[S, R]) handler(events queue.Events, cached *localState[S]) (worker.Handler, error) {
	needsEvents := false
	for _, step := range p.steps {
		needsEvents = needsEvents || step.Async != nil
	}
	if needsEvents && events == nil {
		return nil, errors.New("workflow: async steps require an event store")
	}
	return func(ctx context.Context, job queue.Job) (queue.Transition, error) {
		var state S
		reused := false
		if cached != nil {
			if cached.valid && job.ID == cached.id && job.Kind == cached.kind &&
				job.Version == cached.version && job.Generation == cached.generation &&
				job.ReplayCount == cached.replay && job.WaitKey == "" &&
				job.Attempt == 1 && bytes.Equal(job.Payload, cached.payload) {
				state, reused = cached.state, true
			}
			// Consume exactly once; failures cannot reuse a mutated candidate.
			*cached = localState[S]{}
		}
		step := strings.TrimPrefix(job.Kind, p.name+".")
		if step == job.Kind {
			return queue.Transition{}, fmt.Errorf("workflow: job kind %q is outside %q", job.Kind, p.name)
		}
		info := StepContext{JobID: job.ID, Subject: job.Subject, Attempt: job.Attempt, Generation: job.Generation, ReplayCount: job.ReplayCount, WaitKey: job.WaitKey, WaitDeadline: job.WaitUntil}
		if job.WaitKey != "" {
			if events == nil {
				return queue.Transition{}, errors.New("workflow: waiting job requires an event store")
			}
			readEvent := events.Event
			deadlineEvents, usesStoreClock := events.(queue.DeadlineEvents)
			if usesStoreClock {
				readEvent = deadlineEvents.EventWithDeadline
			}
			event, err := readEvent(ctx, job.ID, job.WaitKey, job.WaitUntil)
			switch {
			case err == nil:
				info.Event, info.HasEvent = event, true
			case errors.Is(err, queue.ErrEventExpired), !usesStoreClock && errors.Is(err, queue.ErrEventPending) && !time.Now().Before(job.WaitUntil):
				info.TimedOut = true
			case errors.Is(err, queue.ErrEventPending):
				return queue.Transition{Wait: &queue.Wait{Key: job.WaitKey, Deadline: job.WaitUntil}, Payload: job.Payload, KeepPayload: true}, nil
			default:
				return queue.Transition{}, err
			}
		}
		if !reused {
			if err := codec.UnmarshalRecord(job.Payload, &state); err != nil {
				return queue.Transition{}, fmt.Errorf("workflow: decode state: %w", err)
			}
		}
		// Build compiles the original ReplaySafe policy into edge permissions.
		// The actual outcome selects the edge; dynamic boundaries and the
		// per-claim limit still take precedence.
		var outcome Outcome[S]
		keepPayload := true
		for n := 1; ; n++ {
			if err := ctx.Err(); err != nil {
				return queue.Transition{}, err
			}
			var err error
			outcome, err = p.Execute(ctx, step, info, state)
			if err != nil {
				return queue.Transition{}, fmt.Errorf("workflow: step %s: %w", step, err)
			}
			if err := ctx.Err(); err != nil {
				return queue.Transition{}, err
			}
			keepPayload = keepPayload && outcome.KeepState
			if n >= p.execution.plan.MaxInlineSteps || info.WaitKey != "" || outcome.Next == "" ||
				outcome.Effect != nil || outcome.BatchEffect || outcome.GroupedEffect != nil ||
				outcome.Spawn != nil || outcome.Wait != nil || outcome.Complete ||
				!p.execution.canInline(step, outcome.Next) {
				break
			}
			step, state = outcome.Next, outcome.State
		}
		transition := queue.Transition{Complete: outcome.Complete, Wait: outcome.Wait, Effect: outcome.Effect, BatchEffect: outcome.BatchEffect, GroupedEffect: outcome.GroupedEffect, Spawn: outcome.Spawn}
		if outcome.Next != "" {
			transition.Next = p.Kind(outcome.Next)
		}
		if outcome.Complete {
			result, err := p.encoding.Marshal(p.result(outcome.State))
			if err != nil {
				return queue.Transition{}, err
			}
			transition.Result = result
		} else if keepPayload {
			transition.KeepPayload = true
			transition.Payload = job.Payload // compatible with legacy adapters
		} else {
			payload, err := p.encoding.Marshal(outcome.State)
			if err != nil {
				return queue.Transition{}, err
			}
			transition.Payload = payload
		}
		// The worker only invokes this private handler again after Advance
		// succeeds. Do not carry state across effects or callback boundaries:
		// effects may mutate captured references after serialization.
		if cached != nil && transition.Next != "" && transition.Effect == nil &&
			info.WaitKey == "" && p.steps[step].Async == nil && p.steps[outcome.Next].Async == nil {
			*cached = localState[S]{valid: true, id: job.ID, kind: transition.Next, version: job.Version,
				generation: job.Generation + 1, replay: job.ReplayCount, payload: transition.Payload, state: outcome.State}
		}
		return transition, nil
	}, nil
}

// NewWorker connects one validated workflow graph to a durable store. All
// declared steps share the worker's configured concurrency and lease policy.
func (p *Plan[S, R]) NewWorker(store queue.Store, events queue.Events, config worker.Config) (*worker.Worker, error) {
	handler, err := p.Handler(events)
	if err != nil {
		return nil, err
	}
	config.Store, config.Kind, config.Version, config.Handler = store, p.name+".*", p.version, handler
	if p.reuseLocalState {
		config.LocalHandler = func() worker.Handler {
			local, err := p.handler(events, &localState[S]{})
			if err != nil {
				return nil
			} // already validated by Handler above
			return local
		}
	}
	if p.propagator != nil {
		config.Propagator = p.propagator
	}
	return worker.New(config)
}

// RunOption configures the bounded direct execution of a synchronous plan.
type RunOption struct{ maxSteps int }

// WithMaxSteps sets the maximum number of handler invocations (default 1024).
func WithMaxSteps(n int) RunOption { return RunOption{maxSteps: n} }

// Run executes the same typed plan and declared edges directly in the
// caller's goroutine. No queue, checkpoint, codec or worker is created.
// The caller owns concurrency, cancellation, external effects and retries.
// Async steps are rejected before execution. Runtime waits, spawn and
// transactional effects are rejected, never silently discarded.
func (p *Plan[S, R]) Run(ctx context.Context, state S, options ...RunOption) (R, error) {
	var zero R
	if ctx == nil || p == nil || p.result == nil {
		return zero, errors.New("workflow: context and plan required")
	}
	limit := 1024
	for _, option := range options {
		if option.maxSteps <= 0 {
			return zero, errors.New("workflow: positive direct step limit required")
		}
		limit = option.maxSteps
	}
	for _, step := range p.steps {
		if step.Async != nil {
			return zero, errors.New("workflow: direct execution does not support async steps")
		}
	}
	step := p.start
	for n := 0; n < limit; n++ {
		if err := ctx.Err(); err != nil {
			return zero, err
		}
		out, err := p.Execute(ctx, step, StepContext{Attempt: 1, Generation: uint64(n)}, state)
		if err != nil {
			return zero, fmt.Errorf("workflow: step %s: %w", step, err)
		}
		if err := ctx.Err(); err != nil {
			return zero, err
		}
		if out.Wait != nil || out.Spawn != nil || out.Effect != nil || out.BatchEffect || out.GroupedEffect != nil {
			return zero, fmt.Errorf("workflow: step %s requires queued execution", step)
		}
		if out.Complete {
			return p.Result(out.State), nil
		}
		step, state = out.Next, out.State
	}
	return zero, errors.New("workflow: direct step limit exceeded")
}
