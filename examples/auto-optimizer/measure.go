package main

import (
	"context"
	"fmt"
	"os"
	"sort"
	"time"

	"github.com/liangyt123/stepharbor/examples/internal/demoruntime"
	recordcodec "github.com/liangyt123/stepharbor/plugins/codec/record"
	"github.com/liangyt123/stepharbor/src/workflow"
)

// Measure an isolated, identical 48-job burst. Observed result latency is
// an upper bound; this is not a fixed-rate production load test.
func measure(ctx context.Context, c config) (measurement, error) {
	var zero measurement
	dir, err := os.MkdirTemp("", "stepharbor-trial-")
	if err != nil {
		return zero, err
	}
	defer os.RemoveAll(dir)
	runtime, closeDB, err := demoruntime.Open(ctx, dir)
	if err != nil {
		return zero, err
	}
	defer closeDB()
	const n = 48
	plan, err := workflow.Build(workflow.Spec[int, int]{Codec: recordcodec.RecordOptions{}, Name: "trial", Version: "1", Start: "first", Result: func(v int) int { return v }, Steps: map[string]workflow.Step[int]{
		"first": {Next: []string{"second"}, Run: func(_ context.Context, _ workflow.StepContext, v int) (workflow.Outcome[int], error) {
			return workflow.Continue(v + 1), nil
		}},
		"second": {Run: func(_ context.Context, _ workflow.StepContext, v int) (workflow.Outcome[int], error) {
			return workflow.Complete(v * 2), nil
		}},
	}})
	if err != nil {
		return zero, err
	}
	cfg := demoruntime.Config(c.Workers)
	cfg.Performance = c.Profile
	w, err := plan.NewWorker(runtime.Base, runtime.Base, cfg)
	if err != nil {
		return zero, err
	}
	for i := 0; i < n; i++ {
		if err := demoruntime.Submit(ctx, runtime, plan, fmt.Sprint(i), i); err != nil {
			return zero, err
		}
	}
	started := time.Now()
	stop := demoruntime.Start(ctx, w)
	defer stop()
	lat := make([]int64, n)
	for i := 0; i < n; i++ {
		got, err := plan.AwaitResult(ctx, runtime.Base, fmt.Sprint(i), 0)
		if err != nil {
			return zero, err
		}
		if got != (i+1)*2 {
			return zero, fmt.Errorf("wrong trial result %d", got)
		}
		lat[i] = time.Since(started).Nanoseconds()
	}
	elapsed := time.Since(started)
	sort.Slice(lat, func(i, j int) bool { return lat[i] < lat[j] })
	return measurement{Config: c, Completed: n, ElapsedNS: elapsed.Nanoseconds(), P99NS: lat[n-1], JobsPerSecond: float64(n) / elapsed.Seconds()}, nil
}
