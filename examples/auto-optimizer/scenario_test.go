package main

import (
	"context"
	"testing"
	"time"

	"stepharbor/examples/internal/exampletest"
	"stepharbor/src/search"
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
