package main

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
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
	var wg sync.WaitGroup
	report := func(err error) {
		if err != nil && ctx.Err() == nil && observe != nil {
			observe(err)
		}
	}
	// Bounded batches and a single dispatcher avoid duplicate admission
	// inside the service. The ledger retains pending work across restart.
	wg.Add(1)
	go func() {
		defer wg.Done()
		tick := time.NewTicker(25 * time.Millisecond)
		defer tick.Stop()
		for ctx.Err() == nil {
			records, err := p.ledger.ReclaimRepeatable(ctx, 2, 90*time.Second)
			report(err)
			if len(records) != 0 {
				var batch sync.WaitGroup
				for _, record := range records {
					batch.Add(1)
					go func() {
						defer batch.Done()
						spec := record.Spec
						req, err := decodeTraining(spec)
						if err != nil {
							report(err)
							return
						}
						work, stop := context.WithDeadline(ctx, spec.Deadline)
						defer stop()
						free, err := capacity.Acquire(work, req.Config.Memory)
						if err == nil {
							defer free()
							var ref artifact.Ref
							ref, err = trainingArtifact(work, blobs, req)
							if err == nil {
								err = p.ledger.Finish(work, record, executor.Status{ID: spec.ID, State: executor.Succeeded, Output: []artifact.Ref{ref}})
							}
						}
						if errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil {
							err = p.ledger.Finish(ctx, record, executor.Status{ID: spec.ID, State: executor.Failed, Error: "simulation deadline elapsed"})
						}
						report(err)
					}()
				}
				batch.Wait()
			}
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
			}
		}
	}()
	// A failed callback is not a failed execution. Retry notification
	// separately, keeping its durable terminal result unchanged.
	wg.Add(1)
	go func() {
		defer wg.Done()
		tick := time.NewTicker(50 * time.Millisecond)
		defer tick.Stop()
		for ctx.Err() == nil {
			records, err := p.ledger.Undelivered(ctx, 64)
			report(err)
			if err == nil {
				for _, record := range records {
					req, err := decodeTraining(record.Spec)
					if err == nil {
						err = deliver(ctx, req)
					}
					if err == nil {
						err = p.ledger.AckNotification(ctx, record.Spec.ID)
					}
					report(err)
				}
			}
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
			}
		}
	}()
	return func() { cancel(); wg.Wait() }
}
