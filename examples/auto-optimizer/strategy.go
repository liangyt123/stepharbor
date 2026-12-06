package main

import (
	"context"
	"fmt"
	"time"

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

func plans(backend search.JoinBackend) (*workflow.Plan[search.State[tuning, trial], search.State[tuning, trial]], *workflow.Plan[trial, measurement], error) {
	child, err := workflow.Build(workflow.Spec[trial, measurement]{Name: "measure", Version: "1", Start: "run", Result: func(s trial) measurement { return s.Result }, Steps: map[string]workflow.Step[trial]{
		"run": {Run: func(ctx context.Context, _ workflow.StepContext, s trial) (workflow.Outcome[trial], error) {
			result, err := measure(ctx, s.Config)
			if err != nil {
				return workflow.Outcome[trial]{}, err
			}
			s.Result = result
			return workflow.Complete(s), nil
		}},
	}})
	if err != nil {
		return nil, nil, err
	}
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
	p, err := search.Build("optimize", "1", search.Limits{MaxRounds: 2, MaxPerRound: 3, MaxCandidates: 5, RoundTimeout: time.Minute}, strategy, child, backend)
	return p, child, err
}
