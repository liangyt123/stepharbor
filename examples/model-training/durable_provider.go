package main

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"stepharbor/plugins/artifact"
	"stepharbor/plugins/executor"
	"stepharbor/plugins/executor/sqlledger"
	"stepharbor/src/resource"
)

// Durable simulator: execution claims are fenced. The local resource budget
// is still process-local. The synthetic
// calculation is repeatable after interruption; real GPU work requires
// provider-side inspection and must not use this restart policy.
type durableProvider struct {
	ledger *sqlledger.Ledger
}

func (p *durableProvider) Submit(ctx context.Context, spec executor.Spec) (executor.Status, error) {
	if spec.Validate() != nil || spec.Kind != "training" || len(spec.Input) != 0 {
		return executor.Status{}, executor.ErrInvalid
	}
	if _, err := decodeTraining(spec); err != nil {
		return executor.Status{}, err
	}
	return p.ledger.Submit(ctx, spec)
}

func (p *durableProvider) Inspect(ctx context.Context, id string) (executor.Status, error) {
	return p.ledger.Inspect(ctx, id)
}

// The fixture does not expose external cancellation. Never assert that a
// running calculation stopped without joining its execution.
func (p *durableProvider) Cancel(ctx context.Context, id string) (executor.Status, error) {
	return p.Inspect(ctx, id)
}

func decodeTraining(spec executor.Spec) (request, error) {
	var req request
	if err := json.Unmarshal([]byte(spec.Parameter), &req); err != nil {
		return req, err
	}
	if req.Key == "" || executionID(req.Job) != spec.ID || req.Config.Memory <= 0 || req.Config.Memory > 8*gib {
		return req, executor.ErrInvalid
	}
	return req, nil
}

func startDurableSimulator(ctx context.Context, p *durableProvider, blobs artifact.Store, capacity *resource.Budget, deliver func(context.Context, request) error, observe func(error)) func() {
	ctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		err := p.ledger.Run(ctx, sqlledger.RunnerConfig{
			Workers: 2, Lease: 3 * time.Second, Poll: 25 * time.Millisecond, Repeatable: true,
			OnError: observe,
			Execute: func(ctx context.Context, spec executor.Spec) (executor.Status, error) {
				req, err := decodeTraining(spec)
				if err != nil {
					return executor.Status{}, err
				}
				work, stop := context.WithDeadline(ctx, spec.Deadline)
				defer stop()
				free, err := capacity.Acquire(work, req.Config.Memory)
				if err == nil {
					defer free()
					var ref artifact.Ref
					ref, err = trainingArtifact(work, blobs, req)
					if err == nil {
						return executor.Status{ID: spec.ID, State: executor.Succeeded, Output: []artifact.Ref{ref}}, nil
					}
				}
				if errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil {
					return executor.Status{ID: spec.ID, State: executor.Failed, Error: "simulation deadline elapsed"}, nil
				}
				return executor.Status{}, err
			},
			Notify: func(ctx context.Context, record sqlledger.Record) error {
				req, err := decodeTraining(record.Spec)
				if err != nil {
					return err
				}
				return deliver(ctx, req)
			},
		})
		if err != nil && observe != nil {
			observe(err)
		}
	}()
	return func() { cancel(); <-done }
}
