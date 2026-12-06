// The local training provider is a fixture, not a production executor.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"

	"stepharbor/plugins/artifact"
	"stepharbor/plugins/executor"
	"stepharbor/src/resource"
)

type execution struct {
	Spec    executor.Spec
	Request request
	Status  executor.Status
}
type provider struct {
	mu         sync.Mutex
	executions map[string]execution
	submitted  chan execution
}

func (p *provider) Submit(ctx context.Context, spec executor.Spec) (executor.Status, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if spec.Validate() != nil || spec.Kind != "training" || len(spec.Input) != 0 {
		return executor.Status{}, executor.ErrInvalid
	}
	if old, ok := p.executions[spec.ID]; ok {
		if old.Spec.Kind != spec.Kind || old.Spec.Parameter != spec.Parameter || !old.Spec.Deadline.Equal(spec.Deadline) {
			return executor.Status{}, executor.ErrConflict
		}
		return old.Status, nil
	}
	var req request
	if err := json.Unmarshal([]byte(spec.Parameter), &req); err != nil {
		return executor.Status{}, err
	}
	if req.Key == "" || executionID(req.Job) != spec.ID || req.Config.Memory <= 0 {
		return executor.Status{}, executor.ErrInvalid
	}
	status := executor.Status{ID: spec.ID, State: executor.Queued}
	e := execution{spec, req, status}
	if p.submitted != nil {
		select {
		case p.submitted <- e:
		case <-ctx.Done():
			return executor.Status{}, ctx.Err()
		}
	}
	p.executions[spec.ID] = e
	return status, nil
}
func (p *provider) Inspect(_ context.Context, id string) (executor.Status, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	e, ok := p.executions[id]
	if !ok {
		return executor.Status{}, executor.ErrMissing
	}
	return e.Status, nil
}
func (p *provider) Cancel(_ context.Context, id string) (executor.Status, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	e, ok := p.executions[id]
	if !ok {
		return executor.Status{}, executor.ErrMissing
	}
	if !e.Status.State.Terminal() {
		e.Status.State = executor.Cancelled
		p.executions[id] = e
	}
	return e.Status, nil
}
func (p *provider) complete(id string, ref artifact.Ref) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	e, ok := p.executions[id]
	if !ok {
		return executor.ErrMissing
	}
	if e.Status.State.Terminal() {
		return errors.New("fixture execution already terminal")
	}
	e.Status = executor.Status{ID: id, State: executor.Succeeded, Output: []artifact.Ref{ref}}
	p.executions[id] = e
	return nil
}
func simulateTraining(ctx context.Context, remote *provider, blobs artifact.Store, capacity *resource.Budget, count int, deliver func(context.Context, request) error) error {
	// Cancel outstanding simulator work before joining on early return.
	workCtx, stopWork := context.WithCancel(ctx)
	var wg sync.WaitGroup
	defer func() {
		stopWork()
		wg.Wait()
	}()
	errs := make(chan error, count)
	for range count {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case e := <-remote.submitted:
			wg.Add(1)
			go func(e execution) {
				defer wg.Done()
				errs <- func() error {
					// Acquire a resource permit before completing simulated training.
					free, err := capacity.Acquire(workCtx, e.Request.Config.Memory)
					if err != nil {
						return err
					}
					defer free()
					fmt.Println("Admitted model:", e.Request.Config.ID)
					return finishTraining(workCtx, deliver, remote, blobs, e)
				}()
			}(e)
		}
	}
	wg.Wait()
	for range count {
		if err := <-errs; err != nil {
			return err
		}
	}
	return nil
}
