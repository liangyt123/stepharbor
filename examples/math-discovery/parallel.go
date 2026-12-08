package main

import recordcodec "github.com/liangyt123/stepharbor/plugins/codec/record"
import appstorage "github.com/liangyt123/stepharbor/plugins/storage/application"

import (
	"context"
	"fmt"
	"time"

	"github.com/liangyt123/stepharbor"
	"github.com/liangyt123/stepharbor/plugins/cache"
	"github.com/liangyt123/stepharbor/plugins/lean"
	"github.com/liangyt123/stepharbor/src/scheduler"
	"github.com/liangyt123/stepharbor/src/worker"
)

type parallelKey struct{}

// One fixed lane per resource class, not per model: different models may
// share the same GPU. The existing scheduler owns admission and cancellation.
func (c *Config) prepareParallel() error {
	if c.Workers < 0 || c.Workers > 16 || c.GPUParallel < 0 || c.GPUParallel > 8 || c.LeanParallel < 0 || c.LeanParallel > 8 {
		return fmt.Errorf("workers must be 1..16; GPU and Lean parallelism 1..8 (zero uses defaults)")
	}
	if c.lanes == nil {
		c.lanes = scheduler.NewLanes(map[string]int{"gpu": max(1, c.GPUParallel), "model": max(1, c.GPUParallel), "lean": max(1, c.LeanParallel), "jev": 1})
	}
	return nil
}

func (c Config) parallelContext(ctx context.Context) context.Context {
	return context.WithValue(ctx, parallelKey{}, c)
}

func (c Config) graphConfig() stepharbor.Config {
	n := max(1, c.Workers)
	return stepharbor.Config{
		Storage: appstorage.SQLite(c.DB), Workers: n,
		Resources: scheduler.ResourceConfig{CPUSlots: n + 2, NetworkSlots: n, LiveSlots: n + 4},
		ConfigureWorker: func(info stepharbor.WorkerInfo, cfg *worker.Config) error {
			switch info.Name {
			case "math-prove", "math-refute", "math-formalize", "math-compute", "math-tool-node":
				// The service may run two 90-second native Lean processes for
				// independent replay, or a trusted proof plus diagnostic probes.
				// Preserve backend limits while allowing admission and cleanup.
				cfg.Timeout = 4 * time.Minute
			}
			return nil
		}, RecordCodec:

		// Preserve the serial binding identity for existing runs. Parallel topology
		// has a separate identity so resume cannot accidentally change graph limits.
		recordcodec.RecordOptions{},
	}
}

func (c Config) parallelVersion(version string) string {
	if c.Workers <= 1 {
		return version
	}
	return "parallel-" + digest(fmt.Sprintf("%s/%d", version, c.Workers))
}

func resourceCall[T any](ctx context.Context, lane string, call func() (T, error)) (out T, err error) {
	c, ok := ctx.Value(parallelKey{}).(Config)
	if !ok || c.lanes == nil {
		return call()
	}
	wait := time.Now()
	progress(c, "resource=%s waiting active=%d/%d", lane, c.lanes.Snapshot(lane).InFlight, c.lanes.Snapshot(lane).Limit)
	err = c.lanes.Do(ctx, lane, func() error {
		progress(c, "resource=%s admitted wait=%s", lane, elapsed(wait))
		start := time.Now()
		defer func() { progress(c, "resource=%s released after %s", lane, elapsed(start)) }()
		out, err = call()
		return err
	})
	return out, err
}

func leanCheck(ctx context.Context, p *lean.Project, source string, timeout time.Duration) ([]byte, error) {
	return resourceCall(ctx, "lean", func() ([]byte, error) { return p.Check(ctx, source, timeout) })
}

type diagnosticResult struct {
	message  string
	premises []string
	ok       bool
}

func parallelDiagnostics(ctx context.Context, sessions *cache.Reader[struct{}, *lean.Session], src string) (string, []string, bool) {
	if sessions == nil {
		return "", nil, false
	}
	var out diagnosticResult
	hit, err := sessions.Use(ctx, struct{}{}, func(session *lean.Session) error {
		var err error
		out, err = resourceCall(ctx, "lean", func() (diagnosticResult, error) {
			msg, matches, ok := diagnostics(ctx, session, src)
			return diagnosticResult{msg, matches, ok}, ctx.Err()
		})
		return err
	})
	return out.message, out.premises, hit && err == nil && out.ok
}
