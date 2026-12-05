// Model training demonstrates remote, long-running jobs and weighted
// admission using a trusted deterministic simulator, not a GPU runtime.
package training

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"stepharbor/examples/internal/exampletest"
	"stepharbor/src/artifact"
	"stepharbor/src/executor"
	"stepharbor/src/queue"
	"stepharbor/src/resource"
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
}

func executionID(job string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(job))) }
func (p *provider) Submit(_ context.Context, spec executor.Spec) (executor.Status, error) {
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
	p.executions[spec.ID] = execution{spec, req, status}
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
func TestModelTrainingScenario(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	f := exampletest.Open(t, ctx, "sqlite", "model_training")
	remote := &provider{executions: map[string]execution{}}
	blobs, err := artifact.NewFilesystem(t.TempDir(), 1<<20)
	exampletest.Must(t, err)
	p, err := plan(remote, blobs)
	exampletest.Must(t, err)
	// This budget estimates concurrent GPU memory, not actual GPU allocation.
	const gib = int64(1 << 30)
	capacity, err := resource.NewBudget(8 * gib)
	exampletest.Must(t, err)
	configs := []config{{"a", 4 * gib, 1}, {"b", 4 * gib, 2}, {"c", 4 * gib, 3}, {"d", 4 * gib, 4}}
	for _, v := range configs {
		exampletest.Submit(t, ctx, f.Base, p, v.ID, trainingState{Config: v, Deadline: time.Now().UTC().Add(time.Minute)})
	}
	h, err := p.Handler(f.Base)
	exampletest.Must(t, err)
	// Drive submissions one at a time and persist all four waits before
	// completing any of them. Recreate the worker plan afterwards.
	for range configs {
		jobs, err := f.Base.Claim(ctx, "training.*", "1", 1, time.Minute)
		exampletest.Must(t, err)
		if len(jobs) != 1 {
			t.Fatal(jobs)
		}
		a, err := h(ctx, jobs[0])
		exampletest.Must(t, err)
		b, err := h(ctx, jobs[0])
		exampletest.Must(t, err)
		if a.Wait == nil || b.Wait == nil || a.Wait.Key != b.Wait.Key {
			t.Fatal("unstable submission key")
		}
		exampletest.Must(t, f.Base.Apply(ctx, jobs[0], a))
	}
	if len(remote.executions) != len(configs) {
		t.Fatal("duplicate submission", len(remote.executions))
	}
	if jobs, err := f.Base.Claim(ctx, "training.*", "1", 1, time.Minute); len(jobs) != 0 || (err != nil && !errors.Is(err, queue.ErrNoJobs)) {
		t.Fatal("remote work should be waiting", jobs, err)
	}
	p, err = plan(remote, blobs)
	exampletest.Must(t, err)
	// Simulated remote jobs compete for estimated memory. Hold the first two
	// permits until both have arrived, making overlap deterministic.
	acquired := make(chan struct{}, len(configs))
	release := make(chan struct{})
	var wg sync.WaitGroup
	errs := make(chan error, len(configs))
	pending := make([]execution, 0, len(remote.executions))
	for _, e := range remote.executions {
		pending = append(pending, e)
	}
	for _, e := range pending {
		wg.Add(1)
		go func(e execution) {
			req := e.Request
			defer wg.Done()
			err := func() error {
				free, err := capacity.Acquire(ctx, req.Config.Memory)
				if err != nil {
					return err
				}
				defer free()
				acquired <- struct{}{}
				select {
				case <-release:
				case <-ctx.Done():
					return ctx.Err()
				}
				payload := []byte(fmt.Sprintf("simulated checkpoint %s", req.Config.ID))
				ref, err := blobs.Put(ctx, bytes.NewReader(payload), "application/octet-stream")
				if err != nil {
					return err
				}
				out := receipt{ID: req.Config.ID, Loss: (req.Config.Rate - 3) * (req.Config.Rate - 3), Output: ref}
				report, err := json.Marshal(out)
				if err != nil {
					return err
				}
				reportRef, err := blobs.Put(ctx, bytes.NewReader(report), "application/json")
				if err != nil {
					return err
				}
				if err := remote.complete(e.Spec.ID, reportRef); err != nil {
					return err
				}
				// Callback is only a wake-up hint. The handler inspects the Executor.
				for range 2 {
					if err := f.Base.Transact(ctx, func(tx queue.Transaction) error { return f.Base.EmitEvent(ctx, tx, req.Job, req.Key, []byte("ready")) }); err != nil {
						return err
					}
				}
				return nil
			}()
			errs <- err
		}(e)
	}
	defer wg.Wait()
	for range 2 {
		select {
		case <-acquired:
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	used, limit := capacity.Stats()
	if used != 8*gib || limit != 8*gib {
		close(release)
		t.Fatal("weighted capacity", used, limit)
	}
	select {
	case <-acquired:
		close(release)
		t.Fatal("third job exceeded capacity")
	default:
	}
	close(release)
	wg.Wait()
	for range configs {
		exampletest.Must(t, <-errs)
	}
	if used, _ := capacity.Stats(); used != 0 {
		t.Fatal("resource permit leaked")
	}
	w, err := p.NewWorker(f.Base, f.Base, exampletest.Config(t, 1))
	exampletest.Must(t, err)
	stop := exampletest.Start(t, ctx, w)
	defer stop()
	best := ""
	bestLoss := 100
	for _, v := range configs {
		got := exampletest.Await(t, ctx, f.Base, p, v.ID)
		if got.Status != "completed" || got.Result.ID != v.ID {
			t.Fatal(got)
		}
		r, err := blobs.Open(ctx, got.Result.Output)
		exampletest.Must(t, err)
		r.Close()
		if got.Result.Loss < bestLoss {
			best, bestLoss = v.ID, got.Result.Loss
		}
	}
	if best != "c" || bestLoss != 0 {
		t.Fatal(best, bestLoss)
	}
	t.Logf("SCENARIO_REPORT scenario=model-training jobs=%d submissions=%d peak_estimated_gib=8 best=%s", len(configs), len(remote.executions), best)
}
