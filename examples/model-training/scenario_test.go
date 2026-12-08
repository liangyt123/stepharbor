package main

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/liangyt123/stepharbor/examples/internal/exampletest"
	"github.com/liangyt123/stepharbor/plugins/artifact"
	"github.com/liangyt123/stepharbor/src/queue"
	"github.com/liangyt123/stepharbor/src/resource"
)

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
	deliver := func(ctx context.Context, req request) error {
		// Deliberate duplicate delivery belongs to the scenario test.
		for range 2 {
			if err := f.Base.Transact(ctx, func(tx queue.Transaction) error { return f.Base.EmitEvent(ctx, tx, req.Job, req.Key, []byte("ready")) }); err != nil {
				return err
			}
		}
		return nil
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
				return finishTraining(ctx, deliver, remote, blobs, e)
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
