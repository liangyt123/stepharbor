package main

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/liangyt123/stepharbor/plugins/executor"
	"github.com/liangyt123/stepharbor/src/workflow"
)

func TestTrainingProviderIdempotency(t *testing.T) {
	ctx := context.Background()
	p := &provider{executions: make(map[string]execution), submitted: make(chan execution, 16)}
	raw, err := json.Marshal(request{Job: "job", Key: "key", Config: config{ID: "model", Memory: 1}})
	if err != nil {
		t.Fatal(err)
	}
	spec := executor.Spec{ID: executor.ExecutionID("job"), Kind: "training", Parameter: string(raw), Deadline: time.Now().Add(time.Minute)}
	var wg sync.WaitGroup
	for range 16 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			s, err := p.Submit(ctx, spec)
			if err != nil || s.State != executor.Queued {
				t.Errorf("submit: %+v %v", s, err)
			}
		}()
	}
	wg.Wait()
	if len(p.submitted) != 1 || len(p.executions) != 1 {
		t.Fatalf("duplicate external execution: %d submissions", len(p.submitted))
	}
	conflict := spec
	conflict.Parameter += " "
	if _, err := p.Submit(ctx, conflict); !errors.Is(err, executor.ErrConflict) {
		t.Fatalf("expected conflict, got %v", err)
	}
	for range 2 {
		s, err := p.Cancel(ctx, spec.ID)
		if err != nil || s.State != executor.Cancelled {
			t.Fatalf("cancel: %+v %v", s, err)
		}
	}
	s, err := p.Submit(ctx, spec)
	if err != nil || s.State != executor.Cancelled || len(p.submitted) != 1 {
		t.Fatalf("cancelled execution was restarted: %+v %v", s, err)
	}
}

func TestTrainingTimeoutAndPrematureCallback(t *testing.T) {
	ctx := context.Background()
	remote := &provider{executions: make(map[string]execution)}
	p, err := plan(remote, nil)
	if err != nil {
		t.Fatal(err)
	}
	state := trainingState{Config: config{ID: "model", Memory: 1}, Deadline: time.Now().Add(time.Minute)}
	out, err := p.Execute(ctx, "train", workflow.StepContext{JobID: "job"}, state)
	if err != nil || out.Wait == nil || out.Complete {
		t.Fatalf("expected wait: %+v %v", out, err)
	}
	info := workflow.StepContext{JobID: "job", WaitKey: out.Wait.Key, HasEvent: true}
	if out, err := p.Execute(ctx, "train", info, state); err == nil || out.Complete {
		t.Fatalf("unconfirmed execution accepted: %+v %v", out, err)
	}
	info.HasEvent, info.TimedOut = false, true
	out, err = p.Execute(ctx, "train", info, state)
	if err != nil || !out.Complete || out.State.Status != "timeout" {
		t.Fatalf("timeout not recorded: %+v %v", out, err)
	}
}
