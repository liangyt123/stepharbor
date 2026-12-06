package stepharbor

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"time"
	"unicode/utf8"

	"stepharbor/src/queue"
	"stepharbor/src/search"
	"stepharbor/src/workflow"
)

// Handle is a typed durable workflow binding. The same name, version and
// logical ID resolve to the same queue ID across application restarts.
type Handle[Q, R any] struct {
	app           *App
	name, version string
	retryable     bool
	enqueue       func(context.Context, queue.Transaction, string, Q) error
	await         func(context.Context, string) (R, error)
}

func registrationName[S, R any](p *workflow.Plan[S, R]) string {
	return "workflow:" + p.Name() + ":" + p.Version()
}

func newHandle[Q, S, R any](a *App, p *workflow.Plan[S, R], input func(Q) S) *Handle[Q, R] {
	return &Handle[Q, R]{
		app: a, name: p.Name(), version: p.Version(),
		enqueue: func(ctx context.Context, tx queue.Transaction, id string, q Q) error {
			return p.Enqueue(ctx, a.backend.base, tx, id, p.Name(), input(q), time.Now().UTC())
		},
		await: func(ctx context.Context, id string) (R, error) { return p.AwaitResult(ctx, a.backend.base, id, 0) },
	}
}

func bindPlan[Q, S, R any](a *App, p *workflow.Plan[S, R], input func(Q) S) (*Handle[Q, R], error) {
	if a == nil || p == nil {
		return nil, errors.New("stepharbor: application and plan are required")
	}
	w, err := p.NewWorker(a.backend.base, a.backend.base, a.workerConfig(a.cfg.Workers))
	if err != nil {
		return nil, err
	}
	if err := a.register(registration{registrationName(p), w}); err != nil {
		return nil, err
	}
	return newHandle(a, p, input), nil
}

// Bind registers an ordinary workflow using the base queue. It does not
// start a worker until App.Start. Use BindSearch for dynamic search children.
func Bind[S, R any](a *App, p *workflow.Plan[S, R]) (*Handle[S, R], error) {
	return bindPlan(a, p, func(s S) S { return s })
}

type taskState[Q, R any] struct {
	Input  Q
	Output R
}

// BindTask registers a durable one-step task. The function may execute more
// than once after a lease failure; external effects must be idempotent.
func BindTask[Q, R any](a *App, name, version string, fn func(context.Context, Q) (R, error)) (*Handle[Q, R], error) {
	if fn == nil {
		return nil, errors.New("stepharbor: task function is required")
	}
	p, err := workflow.Build(workflow.Spec[taskState[Q, R], R]{
		Name: name, Version: version, Start: "run",
		Result: func(s taskState[Q, R]) R { return s.Output },
		Steps: map[string]workflow.Step[taskState[Q, R]]{
			"run": {Run: func(ctx context.Context, _ workflow.StepContext, s taskState[Q, R]) (workflow.Outcome[taskState[Q, R]], error) {
				result, err := fn(ctx, s.Input)
				if err != nil {
					return workflow.Outcome[taskState[Q, R]]{}, err
				}
				s.Output = result
				return workflow.Complete(s), nil
			}},
		},
	})
	if err != nil {
		return nil, err
	}
	h, err := bindPlan(a, p, func(q Q) taskState[Q, R] { return taskState[Q, R]{Input: q} })
	if err != nil {
		return nil, err
	}
	h.retryable = true
	return h, nil
}

// JobID returns the physical ID used by queue inspection and callback APIs.
// Logical IDs are scoped to a workflow name and version within one storage.
func (h *Handle[Q, R]) JobID(id string) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(fmt.Sprintf("%q:%q:%q", h.name, h.version, id))))
}

func validID(id string) bool { return id != "" && len(id) <= 128 && utf8.ValidString(id) }

// Submit commits an initial checkpoint. Duplicate IDs are rejected by the
// store, not silently re-executed. Use Await for a previously submitted ID.
func (h *Handle[Q, R]) Submit(ctx context.Context, id string, input Q) error {
	if !validID(id) {
		return errors.New("stepharbor: logical ID must contain 1 to 128 valid UTF-8 bytes")
	}
	ctx, end, err := h.app.begin(ctx)
	if err != nil {
		return err
	}
	defer end()
	return h.app.backend.base.Transact(ctx, func(tx queue.Transaction) error { return h.enqueue(ctx, tx, h.JobID(id), input) })
}

// Await reads the persisted result or returns a terminal job error.
// Set a caller deadline for jobs that are still active.
// Cancelling this wait does not cancel the durable job.
func (h *Handle[Q, R]) Await(ctx context.Context, id string) (R, error) {
	var zero R
	if !validID(id) {
		return zero, errors.New("stepharbor: invalid logical ID")
	}
	ctx, end, err := h.app.begin(ctx)
	if err != nil {
		return zero, err
	}
	defer end()
	return h.await(ctx, h.JobID(id))
}

// Run is Submit followed by Await. It is not a transaction spanning both;
// a timeout or lost response may leave a durable job that can be awaited.
func (h *Handle[Q, R]) Run(ctx context.Context, id string, input Q) (R, error) {
	var zero R
	if err := h.Submit(ctx, id, input); err != nil {
		return zero, err
	}
	return h.Await(ctx, id)
}

// BindSearch builds the existing Search plan in the application's transaction
// domain and registers both the parent and the join-aware child atomically.
// One parent worker coordinates rounds; child concurrency is Config.Workers.
// The returned handle accepts domain state and retains the full search result.
func BindSearch[S, C, R any](a *App, name, version string, limits search.Limits, strategy search.Strategy[S, C, R], child *workflow.Plan[C, R]) (*Handle[S, search.State[S, C]], error) {
	if a == nil {
		return nil, errors.New("stepharbor: application is required")
	}
	p, err := search.Build(name, version, limits, strategy, child, a.backend.join)
	if err != nil {
		return nil, err
	}
	pw, err := p.NewWorker(a.backend.base, a.backend.base, a.workerConfig(1))
	if err != nil {
		return nil, err
	}
	cw, err := child.NewWorker(a.backend.child, a.backend.base, a.workerConfig(a.cfg.Workers))
	if err != nil {
		return nil, err
	}
	if err := a.register(registration{registrationName(p), pw}, registration{registrationName(child), cw}); err != nil {
		return nil, err
	}
	return newHandle(a, p, func(s S) search.State[S, C] { return search.State[S, C]{Data: s} }), nil
}
