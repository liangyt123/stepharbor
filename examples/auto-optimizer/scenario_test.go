package main

import recordcodec "github.com/liangyt123/stepharbor/plugins/codec/record"
import appstorage "github.com/liangyt123/stepharbor/plugins/storage/application"

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/liangyt123/stepharbor"
	"github.com/liangyt123/stepharbor/examples/internal/exampletest"
	"github.com/liangyt123/stepharbor/src/scheduler"
	"github.com/liangyt123/stepharbor/src/search"
)

func TestAutoOptimizerScenario(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	f := exampletest.Open(t, ctx, "sqlite", "optimizer")
	// Serialize measurement child execution (one trial at a time). A
	// dedicated fixture makes each trial an independent real workflow burst.
	strategy, child, err := tuningSetup()
	exampletest.Must(t, err)
	p, err := search.Build("optimize", "1", tuningLimits(), strategy, child, f.Join)
	exampletest.Must(t, err)
	exampletest.Submit(t, ctx, f.Base, p, "optimizer", search.State[tuning, trial]{})
	pw, err := p.NewWorker(f.Base, f.Base, exampletest.Config(t, 1))
	exampletest.Must(t, err)
	cw, err := child.NewWorker(f.Child, f.Base, exampletest.Config(t, 1))
	exampletest.Must(t, err)
	stop := exampletest.Start(t, ctx, pw, cw)
	defer stop()
	r := exampletest.Await(t, ctx, f.Base, p, "optimizer")
	if r.Status != search.Converged || r.Issued != 5 || len(r.Data.Trials) != 5 || r.Data.Best.JobsPerSecond <= 0 {
		t.Fatal(r)
	}
	t.Logf("SCENARIO_REPORT scenario=auto-optimizer trials=%d selected_workers=%d selected_profile=%s observed_jobs_per_second=%.2f", r.Issued, r.Data.Best.Config.Workers, r.Data.Best.Config.Profile, r.Data.Best.JobsPerSecond)
}

// Unlike the low-level scenario, this uses the same Application resource
// scopes as the runnable demo. It exercises all five nested measurements.
func TestAutoOptimizerApplicationScenario(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	app, err := stepharbor.Open(ctx, stepharbor.Config{
		Storage:   appstorage.SQLite(filepath.Join(t.TempDir(), "optimizer.db")),
		Workers:   1,
		Resources: scheduler.ResourceConfig{CPUSlots: 1, LiveSlots: 2},
		OnError:   func(err error) { t.Error(err) }, RecordCodec: recordcodec.RecordOptions{},
	})
	exampletest.Must(t, err)
	defer func() { exampletest.Must(t, app.Close()) }()
	strategy, child, err := tuningSetup()
	exampletest.Must(t, err)
	handle, err := stepharbor.BindSearch(app, "optimize", "1", tuningLimits(), strategy, child)
	exampletest.Must(t, err)
	exampletest.Must(t, app.Start(ctx))
	report, err := handle.Run(ctx, "optimizer", tuning{})
	exampletest.Must(t, err)
	if report.Status != search.Converged || report.Issued != 5 || len(report.Data.Trials) != 5 {
		t.Fatal(report)
	}
	for _, trial := range report.Data.Trials {
		if trial.Completed != 48 || trial.JobsPerSecond <= 0 || trial.ElapsedNS <= 0 {
			t.Fatal(trial)
		}
	}
}
