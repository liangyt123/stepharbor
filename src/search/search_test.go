package search_test

import (
	"context"
	"errors"
	storagejoin "github.com/liangyt123/stepharbor/plugins/storage/orchestration"
	"testing"
	"time"

	"github.com/liangyt123/stepharbor/internal/scenariotest"
	recordcodec "github.com/liangyt123/stepharbor/plugins/codec/record"
	gormqueue "github.com/liangyt123/stepharbor/plugins/storage/gorm"
	"github.com/liangyt123/stepharbor/src/orchestration"
	"github.com/liangyt123/stepharbor/src/queue"
	"github.com/liangyt123/stepharbor/src/rank"
	"github.com/liangyt123/stepharbor/src/search"
	"github.com/liangyt123/stepharbor/src/workflow"
)

type parameter struct {
	Threads int
	Batch   int
}
type objective struct{ Cost int }
type tuning struct {
	Center   parameter
	BestCost int
	Round    int
}

func TestParameterSearch(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	db := scenariotest.Open(t, "sqlite", "tuning_jobs", "tuning_events", "tuning_results", "tuning_groups", "tuning_children")
	base := gormqueue.Store{DB: db, Tables: queue.TableNames{Jobs: "tuning_jobs", Events: "tuning_events", Results: "tuning_results"}}
	join, err := storagejoin.NewSQL(base, "tuning")
	if err != nil {
		t.Fatal(err)
	}
	must := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	must(join.EnsureTables(ctx))
	child, err := workflow.Build(workflow.Spec[parameter, objective]{Codec: recordcodec.RecordOptions{}, Name: "parameter", Version: "1", Start: "evaluate",
		Result: func(p parameter) objective { return objective{(p.Threads-4)*(p.Threads-4) + (p.Batch-8)*(p.Batch-8)} },
		Steps: map[string]workflow.Step[parameter]{"evaluate": {Run: func(_ context.Context, _ workflow.StepContext, p parameter) (workflow.Outcome[parameter], error) {
			return workflow.Complete(p), nil
		}}}})
	must(err)
	strategy := search.Strategy[tuning, parameter, objective]{
		Generate: func(_ context.Context, s tuning, limit int) ([]parameter, error) {
			all := []parameter{{s.Center.Threads + 2, s.Center.Batch}, {s.Center.Threads, s.Center.Batch + 4}}
			return all[:min(limit, len(all))], nil
		},
		Update: func(_ context.Context, s tuning, rows []search.Evaluation[parameter, objective]) (tuning, error) {
			if len(rows) == 0 {
				return s, errors.New("no evaluations")
			}
			best := rank.TopK(rows, 1, func(a, b search.Evaluation[parameter, objective]) bool { return a.Value.Cost < b.Value.Cost })[0]
			if best.Failed || best.Cancelled {
				return s, errors.New("evaluation failed")
			}
			s.Center, s.BestCost = best.Candidate, best.Value.Cost
			s.Round++
			return s, nil
		},
		Stop: func(s tuning) bool { return s.Round > 0 && s.BestCost == 0 },
	}
	// Two rounds: (2,4) -> (2,8) -> (4,8). The parent is reconstructed
	// between transitions; the actual SQL queue owns every checkpoint.
	limits := search.Limits{MaxRounds: 4, MaxPerRound: 2, MaxCandidates: 4, RoundTimeout: time.Minute}
	build := func() *workflow.Plan[search.State[tuning, parameter], search.State[tuning, parameter]] {
		p, err := search.Build("tune", "1", limits, strategy, child, join)
		must(err)
		return p
	}
	parent := build()
	must(base.Transact(ctx, func(tx queue.Transaction) error {
		return parent.Enqueue(ctx, base, tx, "tune", "test", search.State[tuning, parameter]{Data: tuning{Center: parameter{2, 4}}}, time.Now())
	}))
	children := join.ChildStore()
	ch, err := child.Handler(base)
	must(err)
	var groups []string
	for i := 0; i < 5; i++ {
		parent = build()
		jobs, err := base.Claim(ctx, "tune.*", "1", 1, time.Minute)
		must(err)
		if len(jobs) != 1 {
			t.Fatal("parent claim", i, jobs)
		}
		h, err := parent.Handler(base)
		must(err)
		change, err := h(ctx, jobs[0])
		must(err)
		must(base.Apply(ctx, jobs[0], change))
		if change.Wait == nil {
			continue
		}
		groups = append(groups, change.Wait.Key)
		work, err := children.Claim(ctx, "parameter.*", "1", 2, time.Minute)
		must(err)
		if len(work) != 2 {
			t.Fatal(work)
		}
		batch := make([]queue.ApplyItem, len(work))
		for j, w := range work {
			tr, err := ch(ctx, w)
			must(err)
			batch[j] = queue.ApplyItem{Job: w, Transition: tr}
		}
		for _, err := range children.ApplyBatch(ctx, batch) {
			must(err)
		}
	}
	result, err := parent.LoadResult(ctx, base, "tune")
	must(err)
	if result.Status != search.Converged || result.Round != 2 || result.Issued != 4 || result.Data.Center != (parameter{4, 8}) || result.Data.BestCost != 0 || len(groups) != 2 || groups[0] == groups[1] {
		t.Fatalf("unexpected result %+v groups=%v", result, groups)
	}
}

func TestSearchLimitsAndTimeout(t *testing.T) {
	ctx := context.Background()
	// These paths need no database I/O. Use a valid SQL adapter type so
	// Build can choose its spawn contract, but never commit an effect.
	db := scenariotest.Open(t, "sqlite", "limits_jobs", "limits_events", "limits_results", "limits_groups", "limits_children")
	join, err := storagejoin.NewSQL(gormqueue.Store{DB: db, Tables: queue.TableNames{Jobs: "limits_jobs", Events: "limits_events", Results: "limits_results"}}, "limits")
	if err != nil {
		t.Fatal(err)
	}
	child, err := workflow.Build(workflow.Spec[int, int]{Codec: recordcodec.RecordOptions{}, Name: "evaluate", Version: "1", Start: "run", Result: func(n int) int { return n }, Steps: map[string]workflow.Step[int]{"run": {Run: func(_ context.Context, _ workflow.StepContext, n int) (workflow.Outcome[int], error) {
		return workflow.Complete(n), nil
	}}}})
	if err != nil {
		t.Fatal(err)
	}
	strategy := search.Strategy[int, int, int]{
		Generate: func(_ context.Context, s, limit int) ([]int, error) {
			if s == 0 {
				return nil, nil
			}
			return []int{1, 2}, nil
		},
		Update: func(_ context.Context, s int, _ []search.Evaluation[int, int]) (int, error) { return s, nil },
		Stop:   func(s int) bool { return s < 0 },
	}
	limits := search.Limits{MaxRounds: 2, MaxPerRound: 2, MaxCandidates: 3, RoundTimeout: time.Minute}
	p, err := search.Build("search", "1", limits, strategy, child, join)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		s    search.State[int, int]
		want search.Status
	}{
		{search.State[int, int]{Data: -1}, search.Converged},
		{search.State[int, int]{Data: 1, Round: 2}, search.RoundLimit},
		{search.State[int, int]{Data: 1, Issued: 3}, search.CandidateLimit},
		{search.State[int, int]{Data: 0}, search.NoCandidates},
	} {
		out, err := p.Execute(ctx, "round", workflow.StepContext{JobID: "test", Subject: "test"}, tc.s)
		if err != nil || !out.Complete || out.State.Status != tc.want {
			t.Fatal(out, err)
		}
	}
	// The generator must not exceed the remaining candidate budget.
	if _, err := p.Execute(ctx, "round", workflow.StepContext{JobID: "test", Subject: "test"}, search.State[int, int]{Data: 1, Issued: 2}); err == nil {
		t.Fatal("accepted oversize generation")
	}
	g := orchestration.NewGroup("test", 0, 0, time.Now().Add(-time.Second))
	state := search.State[int, int]{Data: 1, Pending: []int{1}, Issued: 1, Group: g}
	out, err := p.Execute(ctx, "round", workflow.StepContext{JobID: "test", WaitKey: g.Key(), TimedOut: true}, state)
	if err != nil || !out.Complete || out.State.Status != search.TimedOut || len(out.State.Pending) != 1 || out.State.Group.ID != g.ID {
		t.Fatal(out, err)
	}
}
