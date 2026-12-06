package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	"stepharbor/src/artifact"
	"stepharbor/src/executor"
	"stepharbor/src/workflow"
)

type config struct {
	ID     string
	Memory int64
	Rate   int
}
type receipt struct {
	ID     string
	Loss   int
	Output artifact.Ref
}
type trainingState struct {
	Config   config
	Deadline time.Time
	Result   receipt
	Status   string
}
type request struct {
	Job, Key string
	Config   config
}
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

func executionID(job string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(job))) }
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
func plan(remote executor.Executor, blobs artifact.Store) (*workflow.Plan[trainingState, trainingState], error) {
	return workflow.Build(workflow.Spec[trainingState, trainingState]{Name: "training", Version: "1", Start: "train", Result: func(s trainingState) trainingState { return s }, Steps: map[string]workflow.Step[trainingState]{
		"train": {Async: &workflow.Async[trainingState]{
			Timeout: time.Minute,
			Start: func(ctx context.Context, info workflow.StepContext, s trainingState, key string) error {
				raw, err := json.Marshal(request{info.JobID, key, s.Config})
				if err != nil {
					return err
				}
				_, err = remote.Submit(ctx, executor.Spec{ID: executionID(info.JobID), Kind: "training", Parameter: string(raw), Deadline: s.Deadline})
				return err
			},
			OnEvent: func(ctx context.Context, info workflow.StepContext, s trainingState, _ []byte) (workflow.Outcome[trainingState], error) {
				var zero workflow.Outcome[trainingState]
				id := executionID(info.JobID)
				status, err := remote.Inspect(ctx, id)
				if err != nil {
					return zero, err
				}
				if err := status.Validate(id); err != nil {
					return zero, err
				}
				if status.State != executor.Succeeded || len(status.Output) != 1 {
					return zero, errors.New("training execution not confirmed")
				}
				reader, err := blobs.Open(ctx, status.Output[0])
				if err != nil {
					return zero, err
				}
				defer reader.Close()
				if err := json.NewDecoder(reader).Decode(&s.Result); err != nil {
					return zero, err
				}
				if s.Result.ID != s.Config.ID || s.Result.Output.Validate() != nil {
					return zero, errors.New("invalid training receipt")
				}
				s.Status = "completed"
				return workflow.Complete(s), nil
			},
			OnTimeout: func(_ context.Context, _ workflow.StepContext, s trainingState) (workflow.Outcome[trainingState], error) {
				s.Status = "timeout"
				return workflow.Complete(s), nil
			},
		}},
	}})
}
