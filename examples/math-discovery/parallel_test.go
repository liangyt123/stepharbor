package main

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestParallelExploration(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	c := Config{DB: filepath.Join(t.TempDir(), "parallel.db"), ID: "parallel", Rounds: 1, Workers: 3}
	var active atomic.Int32
	ready := make(chan struct{})
	r, err := explore(ctx, c, "integer powers", func(ctx context.Context, prompt string) (explorationReply, error) {
		if strings.Contains(prompt, "Task: Decompose") || strings.Contains(prompt, "Task: Critically") {
			return explorationReply{Text: "test"}, nil
		}
		if active.Add(1) == 3 {
			close(ready)
		}
		select {
		case <-ready:
		case <-ctx.Done():
			return explorationReply{}, ctx.Err()
		}
		return explorationReply{Text: "test"}, nil
	})
	if err != nil || len(r.Values) != 5 || active.Load() != 3 {
		t.Fatalf("parallel result=%v calls=%d err=%v", r.Values, active.Load(), err)
	}
}

func TestParallelCandidateVerification(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	c := Config{DB: filepath.Join(t.TempDir(), "candidates.db"), ID: "parallel", Rounds: 1, Budget: 3, Workers: 3, Benchmark: "fixed", Offline: true}
	var entered atomic.Int32
	ready := make(chan struct{})
	check := func(ctx context.Context, c Candidate) (Receipt, error) {
		if entered.Add(1) == 3 {
			close(ready)
		}
		select {
		case <-ready:
		case <-ctx.Done():
			return Receipt{}, ctx.Err()
		}
		return verify(nil, true)(ctx, c)
	}
	result, err := run(ctx, c, "offline", nil, check)
	if err != nil {
		t.Fatal(err)
	}
	s, err := final(result)
	if err != nil || len(s.Findings) != 3 || entered.Load() != 3 {
		t.Fatalf("findings=%v calls=%d err=%v", s.Findings, entered.Load(), err)
	}
	c.Resume = true
	if _, err := run(ctx, c, "offline", nil, func(context.Context, Candidate) (Receipt, error) {
		return Receipt{}, fmt.Errorf("unexpected resume execution")
	}); err != nil {
		t.Fatal(err)
	}
}

func TestResourceLanesIsolateGPUAndLean(t *testing.T) {
	c := Config{Workers: 3, GPUParallel: 1, LeanParallel: 2}
	if err := c.prepareParallel(); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(c.parallelContext(context.Background()), 5*time.Second)
	defer cancel()
	gpuStarted, release := make(chan struct{}), make(chan struct{})
	done := make(chan error, 1)
	go func() {
		_, err := resourceCall(ctx, "gpu", func() (int, error) {
			close(gpuStarted)
			select {
			case <-release:
				return 1, nil
			case <-ctx.Done():
				return 0, ctx.Err()
			}
		})
		done <- err
	}()
	<-gpuStarted
	// A CPU/Lean operation can run while a GPU permit is occupied.
	if _, err := resourceCall(ctx, "lean", func() (int, error) { return 1, nil }); err != nil {
		t.Fatal(err)
	}
	short, stop := context.WithTimeout(ctx, 20*time.Millisecond)
	defer stop()
	if _, err := resourceCall(short, "gpu", func() (int, error) { t.Error("GPU limit exceeded"); return 0, nil }); err == nil {
		t.Fatal("expected cancellation")
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if c.lanes.Snapshot("gpu").Peak != 1 || c.lanes.Snapshot("gpu").InFlight != 0 {
		t.Fatal("GPU lane leak")
	}
}
