// Auto optimizer measures real local workflow profiles without modifying code.
package optimizer

import (
	"context"
	"fmt"
	"sort"
	"testing"
	"time"

	"stepharbor/examples/internal/exampletest"
	"stepharbor/src/rank"
	"stepharbor/src/search"
	"stepharbor/src/worker"
	"stepharbor/src/workflow"
)

type config struct {
	Workers int
	Profile worker.PerformanceProfile
}
type measurement struct {
	Config           config
	Completed        int
	ElapsedNS, P99NS int64
	JobsPerSecond    float64
}
type trial struct {
	Config config
	Result measurement
}
type tuning struct {
	Stage  int
	Best   measurement
	Trials []measurement
}

// Each measured candidate owns its fixture and workers. Use one evaluation
// worker to avoid simultaneous trials contaminating measured performance.
func measure(t *testing.T, ctx context.Context, c config) measurement {
	t.Helper()
	f := exampletest.Open(t, ctx, "sqlite", "optimizer_trial")
	const n = 48
	plan, err := workflow.Build(workflow.Spec[int, int]{Name: "trial", Version: "1", Start: "first", Result: func(v int) int { return v }, Steps: map[string]workflow.Step[int]{
		"first": {Next: []string{"second"}, Run: func(_ context.Context, _ workflow.StepContext, v int) (workflow.Outcome[int], error) {
			return workflow.Continue(v + 1), nil
		}},
		"second": {Run: func(_ context.Context, _ workflow.StepContext, v int) (workflow.Outcome[int], error) {
			return workflow.Complete(v * 2), nil
		}},
	}})
	exampletest.Must(t, err)
	cfg := exampletest.Config(t, c.Workers)
	cfg.Performance = c.Profile
	w, err := plan.NewWorker(f.Base, f.Base, cfg)
	exampletest.Must(t, err)
	// Queue an identical burst before starting workers. Includes drain and
	// polling, not offered QPS; per-result observation latency is an upper bound.
	for i := 0; i < n; i++ {
		exampletest.Submit(t, ctx, f.Base, plan, fmt.Sprint(i), i)
	}
	started := time.Now()
	stop := exampletest.Start(t, ctx, w)
	defer stop()
	lat := make([]int64, n)
	for i := 0; i < n; i++ {
		got := exampletest.Await(t, ctx, f.Base, plan, fmt.Sprint(i))
		if got != (i+1)*2 {
			t.Fatalf("wrong result %d", got)
		}
		lat[i] = time.Since(started).Nanoseconds()
	}
	elapsed := time.Since(started)
	sort.Slice(lat, func(i, j int) bool { return lat[i] < lat[j] })
	return measurement{Config: c, Completed: n, ElapsedNS: elapsed.Nanoseconds(), P99NS: lat[n-1], JobsPerSecond: float64(n) / elapsed.Seconds()}
}
func TestAutoOptimizerScenario(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	f := exampletest.Open(t, ctx, "sqlite", "optimizer")
	// Serialize measurement child execution (one trial at a time). A
	// dedicated fixture makes each trial an independent real workflow burst.
	child, err := workflow.Build(workflow.Spec[trial, measurement]{Name: "measure", Version: "1", Start: "run", Result: func(s trial) measurement { return s.Result }, Steps: map[string]workflow.Step[trial]{
		"run": {Run: func(ctx context.Context, _ workflow.StepContext, s trial) (workflow.Outcome[trial], error) {
			s.Result = measure(t, ctx, s.Config)
			return workflow.Complete(s), nil
		}},
	}})
	exampletest.Must(t, err)
	strategy := search.Strategy[tuning, trial, measurement]{
		Generate: func(_ context.Context, s tuning, limit int) ([]trial, error) {
			var out []trial
			if s.Stage == 0 {
				out = []trial{{Config: config{2, worker.Auto}}, {Config: config{4, worker.Latency}}, {Config: config{4, worker.Throughput}}}
			} else {
				out = []trial{{Config: s.Best.Config}, {Config: config{8, s.Best.Config.Profile}}}
			}
			return out[:min(limit, len(out))], nil
		},
		Update: func(_ context.Context, s tuning, rows []search.Evaluation[trial, measurement]) (tuning, error) {
			var values []measurement
			for _, r := range rows {
				if r.Failed || r.Cancelled || r.Value.Completed != 48 {
					return s, fmt.Errorf("invalid trial")
				}
				values = append(values, r.Value)
				s.Trials = append(s.Trials, r.Value)
			}
			if s.Stage > 0 {
				values = append(values, s.Best)
			}
			s.Best = rank.TopK(values, 1, func(a, b measurement) bool { return a.JobsPerSecond > b.JobsPerSecond })[0]
			s.Stage++
			return s, nil
		},
		Stop: func(s tuning) bool { return s.Stage == 2 },
	}
	p, err := search.Build("optimize", "1", search.Limits{MaxRounds: 2, MaxPerRound: 3, MaxCandidates: 5, RoundTimeout: time.Minute}, strategy, child, f.Join)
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
