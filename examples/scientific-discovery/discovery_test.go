package main

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/liangyt123/stepharbor/examples/internal/exampletest"
	"github.com/liangyt123/stepharbor/internal/scenariotest"
	recordcodec "github.com/liangyt123/stepharbor/plugins/codec/record"
	"github.com/liangyt123/stepharbor/src/orchestration"
	"github.com/liangyt123/stepharbor/src/queue"
	"github.com/liangyt123/stepharbor/src/search"
	"github.com/liangyt123/stepharbor/src/workflow"
)

// A single round with a cheap, pure objective isolates fan-out/Join costs.
// It uses the same Search coordinator as the external multi-round scenario.
type research struct {
	Count, Best, Score, Failed int
	Done                       bool
}

func loadPlans(join orchestration.SpawnBackend, n int) (*workflow.Plan[search.State[research, int], search.State[research, int]], *workflow.Plan[int, int], error) {
	child, err := workflow.Build(workflow.Spec[int, int]{Codec: recordcodec.RecordOptions{}, Name: "experiment", Version: "1", Start: "evaluate",
		Result: func(v int) int { return (v - 7) * (v - 7) },
		Steps: map[string]workflow.Step[int]{"evaluate": {Run: func(_ context.Context, _ workflow.StepContext, v int) (workflow.Outcome[int], error) {
			return workflow.Complete(v), nil
		}}},
	})
	if err != nil {
		return nil, nil, err
	}
	strategy := search.Strategy[research, int, int]{
		Generate: func(_ context.Context, s research, limit int) ([]int, error) {
			if s.Count < 1 || s.Count > limit {
				return nil, errors.New("invalid experiment count")
			}
			values := make([]int, s.Count)
			for i := range values {
				values[i] = i
			}
			return values, nil
		},
		Update: func(_ context.Context, s research, rows []search.Evaluation[int, int]) (research, error) {
			s.Score = int(^uint(0) >> 1)
			for _, r := range rows {
				if r.Failed || r.Cancelled {
					s.Failed++
					continue
				}
				if r.Value < s.Score {
					s.Score, s.Best = r.Value, r.Candidate
				}
			}
			s.Done = true
			return s, nil
		},
		Stop: func(s research) bool { return s.Done },
	}
	p, err := search.Build("research", "1", search.Limits{MaxRounds: 1, MaxPerRound: n, MaxCandidates: n, RoundTimeout: time.Minute}, strategy, child, join)
	return p, child, err
}

func runDiscoveryLoad(t *testing.T, backend string) {
	t.Helper()
	for _, n := range []int{10, scenariotest.Size(100, 1000)} {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
			defer cancel()
			f := exampletest.Open(t, ctx, backend, "discovery")
			parent, _, err := loadPlans(f.Join, n)
			exampletest.Must(t, err)
			exampletest.Submit(t, ctx, f.Base, parent, "research", search.State[research, int]{Data: research{Count: n}})
			jobs, err := f.Base.Claim(ctx, "research.*", "1", 1, time.Minute)
			exampletest.Must(t, err)
			if len(jobs) != 1 {
				t.Fatal(jobs)
			}
			h, err := parent.Handler(f.Base)
			exampletest.Must(t, err)
			change, err := h(ctx, jobs[0])
			exampletest.Must(t, err)
			start := time.Now()
			exampletest.Must(t, f.Base.Apply(ctx, jobs[0], change))
			if err := f.Base.Apply(ctx, jobs[0], change); !errors.Is(err, queue.ErrLeaseLost) {
				t.Fatal("duplicate spawn", err)
			}
			// Reconstruct the typed plans after the durable spawn.
			p, child, err := loadPlans(f.Join, n)
			exampletest.Must(t, err)
			pw, err := p.NewWorker(f.Base, f.Base, exampletest.Config(t, 2))
			exampletest.Must(t, err)
			cw, err := child.NewWorker(f.Child, f.Base, exampletest.Config(t, 12))
			exampletest.Must(t, err)
			stop := exampletest.Start(t, ctx, pw, cw)
			defer stop()
			result := exampletest.Await(t, ctx, f.Base, p, "research")
			if result.Status != search.Converged || result.Round != 1 || result.Issued != n || result.Data.Best != 7 || result.Data.Score != 0 || result.Data.Failed != 0 {
				t.Fatal(result)
			}
			rows, err := f.Join.Results(ctx, result.Group)
			exampletest.Must(t, err)
			if len(rows) != n {
				t.Fatal("wrong join size", len(rows))
			}
			elapsed := time.Since(start)
			t.Logf("SCENARIO_REPORT scenario=scientific-discovery backend=%s children=%d elapsed=%s experiments_per_second=%.2f", backend, n, elapsed, float64(n)/elapsed.Seconds())
		})
	}
}

// Keep the CI entry points and historical report names stable.
func TestScientificDiscoveryScenario(t *testing.T) {
	for _, backend := range []string{"sqlite", "postgres", "mysql"} {
		t.Run(backend, func(t *testing.T) { runDiscoveryLoad(t, backend) })
	}
}
func TestScientificDiscoveryRedisScenario(t *testing.T) { runDiscoveryLoad(t, "redis") }
