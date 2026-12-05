package discovery

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"stepharbor/internal/scenariotest"
	"stepharbor/src/codec"
	"stepharbor/src/orchestration"
	"stepharbor/src/queue"
	gormqueue "stepharbor/src/queue/gorm"
	"stepharbor/src/worker"
	"stepharbor/src/workflow"
)

type experiment struct{ Candidate int }
type research struct {
	Count  int
	Group  orchestration.Group
	Best   int
	Score  int
	Failed int
	Status string
}

// A deterministic optimization objective makes the result independently
// verifiable. Real model proposals and isolated executors can replace it.
type joinReader interface {
	Results(context.Context, orchestration.Group) ([]orchestration.ChildResult, error)
}

func plans(store joinReader) (*workflow.Plan[research, research], *workflow.Plan[experiment, int], error) {
	child, err := workflow.Build(workflow.Spec[experiment, int]{Name: "experiment", Version: "1", Start: "evaluate", Result: func(s experiment) int { return (s.Candidate - 7) * (s.Candidate - 7) },
		Steps: map[string]workflow.Step[experiment]{"evaluate": {Run: func(_ context.Context, _ workflow.StepContext, s experiment) (workflow.Outcome[experiment], error) {
			return workflow.Complete(s), nil
		}}}})
	if err != nil {
		return nil, nil, err
	}
	parent, err := workflow.Build(workflow.Spec[research, research]{Name: "research", Version: "1", Start: "search", Result: func(s research) research { return s },
		Steps: map[string]workflow.Step[research]{"search": {Run: func(ctx context.Context, info workflow.StepContext, s research) (workflow.Outcome[research], error) {
			if info.TimedOut {
				s.Status = "timeout"
				return workflow.Complete(s), nil
			}
			if info.HasEvent {
				rows, err := store.Results(ctx, s.Group)
				if err != nil {
					return workflow.Outcome[research]{}, err
				}
				s.Score = int(^uint(0) >> 1)
				for _, row := range rows {
					if row.Failed {
						s.Failed++
						continue
					}
					var score int
					if err := codec.UnmarshalRecord(row.Payload, &score); err != nil {
						return workflow.Outcome[research]{}, err
					}
					if score < s.Score {
						s.Score, s.Best = score, row.Index
					}
				}
				s.Status = "completed"
				return workflow.Complete(s), nil
			}
			if s.Count < 1 || s.Count > orchestration.MaxChildren {
				return workflow.Outcome[research]{}, errors.New("invalid experiment count")
			}
			s.Group = orchestration.NewGroup(info.JobID, info.Generation, info.ReplayCount, time.Now().Add(time.Minute))
			jobs := make([]queue.Job, s.Count)
			for i := range jobs {
				j, err := child.NewJob(ctx, s.Group.ChildID(i), info.Subject, experiment{i}, time.Now())
				if err != nil {
					return workflow.Outcome[research]{}, err
				}
				jobs[i] = j
			}
			out := workflow.Wait(s, s.Group.Key(), s.Group.Deadline)
			if sql, ok := store.(orchestration.Store); ok {
				out.Effect = orchestration.SpawnEffect(sql, s.Group, jobs)
			} else {
				out.Spawn = s.Group.Spawn(jobs)
			}
			return out, nil
		}}}})
	return parent, child, err
}

func TestScientificDiscoveryScenario(t *testing.T) {
	for _, backend := range []string{"sqlite", "postgres", "mysql"} {
		t.Run(backend, func(t *testing.T) {
			db := scenariotest.Open(t, backend, "discovery_jobs", "discovery_events", "discovery_results", "discovery_groups", "discovery_children")
			base := gormqueue.Store{DB: db, Tables: queue.TableNames{Jobs: "discovery_jobs", Events: "discovery_events", Results: "discovery_results"}}
			store, err := orchestration.NewSQL(base, "discovery")
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
			defer cancel()
			if err := store.EnsureTables(ctx); err != nil {
				t.Fatal(err)
			}
			parent, _, err := plans(store)
			if err != nil {
				t.Fatal(err)
			}
			for _, n := range []int{10, scenariotest.Size(100, 1000)} {
				id := fmt.Sprintf("research-%d", n)
				if err := base.Transact(ctx, func(tx queue.Transaction) error {
					return parent.Enqueue(ctx, base, tx, id, "science", research{Count: n}, time.Now())
				}); err != nil {
					t.Fatal(err)
				}
				// Persist the parent wait before starting workers. Recreate the adapter
				// afterwards to simulate restart with no process-local join state.
				jobs, err := base.Claim(ctx, "research.*", "1", 1, time.Minute)
				if err != nil || len(jobs) != 1 {
					t.Fatalf("claim parent: %v %v", jobs, err)
				}
				h, err := parent.Handler(base)
				if err != nil {
					t.Fatal(err)
				}
				transition, err := h(ctx, jobs[0])
				if err != nil {
					t.Fatal(err)
				}
				start := time.Now()
				if err := base.Apply(ctx, jobs[0], transition); err != nil {
					t.Fatal(err)
				}
				if err := base.Apply(ctx, jobs[0], transition); !errors.Is(err, queue.ErrLeaseLost) {
					t.Fatalf("duplicate parent apply: %v", err)
				}
				restarted, err := orchestration.NewSQL(base, "discovery")
				if err != nil {
					t.Fatal(err)
				}
				p, c, err := plans(restarted)
				if err != nil {
					t.Fatal(err)
				}
				runCtx, stop := context.WithCancel(ctx)
				pw, err := p.NewWorker(base, base, worker.Config{Concurrency: 2, Poll: 5 * time.Millisecond, OnError: func(e error) { t.Error(e) }})
				if err != nil {
					stop()
					t.Fatal(err)
				}
				cw, err := c.NewWorker(restarted.ChildStore(), base, worker.Config{Concurrency: 12, Poll: 5 * time.Millisecond, OnError: func(e error) { t.Error(e) }})
				if err != nil {
					stop()
					t.Fatal(err)
				}
				pDone, cDone := make(chan struct{}), make(chan struct{})
				go func() { defer close(pDone); pw.Run(runCtx) }()
				go func() { defer close(cDone); cw.Run(runCtx) }()
				var result research
				for {
					result, err = p.LoadResult(ctx, base, id)
					if err == nil {
						break
					}
					select {
					case <-ctx.Done():
						stop()
						<-pDone
						<-cDone
						t.Fatal(ctx.Err())
					case <-time.After(10 * time.Millisecond):
					}
				}
				stop()
				<-pDone
				<-cDone
				if result.Status != "completed" || result.Best != 7 || result.Score != 0 || result.Failed != 0 {
					t.Fatalf("wrong research result: %+v", result)
				}
				rows, err := restarted.Results(ctx, result.Group)
				if err != nil || len(rows) != n {
					t.Fatalf("join results=%d err=%v", len(rows), err)
				}
				elapsed := time.Since(start)
				t.Logf("SCENARIO_REPORT scenario=scientific-discovery backend=%s children=%d elapsed=%s experiments_per_second=%.2f", backend, n, elapsed, float64(n)/elapsed.Seconds())
			}
		})
	}
}
