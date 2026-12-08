// The local training provider is a fixture, not a production executor.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"sync"

	"github.com/liangyt123/stepharbor/plugins/artifact"
	"github.com/liangyt123/stepharbor/plugins/executor"
	"github.com/liangyt123/stepharbor/src/resource"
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
	if req.Key == "" || executor.ExecutionID(req.Job) != spec.ID || req.Config.Memory <= 0 {
		return executor.Status{}, executor.ErrInvalid
	}
	status := executor.Status{ID: spec.ID, State: executor.Queued}
	e := execution{spec, req, status}
	if p.submitted != nil {
		select {
		case p.submitted <- e:
		case <-ctx.Done():
			return executor.Status{}, ctx.Err()
		default:
			return executor.Status{}, errors.New("training simulator queue full")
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

// Fixed workers consume a bounded queue for the lifetime of the service.
// The provider is a local simulator; failures are logged and the workflow
// retains its own timeout rather than inventing a successful callback.
func startSimulator(ctx context.Context, remote *provider, blobs artifact.Store, capacity *resource.Budget, deliver func(context.Context, request) error, observe func(error)) func() {
	ctx, cancel := context.WithCancel(ctx)
	var wg sync.WaitGroup
	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-ctx.Done():
					return
				case e := <-remote.submitted:
					err := func() error {
						work, stop := context.WithDeadline(ctx, e.Spec.Deadline)
						defer stop()
						free, err := capacity.Acquire(work, e.Request.Config.Memory)
						if err != nil {
							return err
						}
						defer free()
						return finishTraining(work, deliver, remote, blobs, e)
					}()
					if err != nil && ctx.Err() == nil && observe != nil {
						observe(err)
					}
				}
			}
		}()
	}
	return func() {
		cancel()
		wg.Wait()
	}
}
