// Deep research recursively decomposes a question into bounded subquestions.
package research

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"stepharbor/examples/internal/exampletest"
	"stepharbor/src/codec"
	"stepharbor/src/orchestration"
	"stepharbor/src/workflow"
)

type question struct {
	Path     string
	Depth    int
	Group    orchestration.Group
	Evidence []string
}
type answer struct{ Leaves []string }

func plans(backend orchestration.JoinReader) (*workflow.Plan[question, answer], *workflow.Plan[question, answer], error) {
	var node *workflow.Plan[question, answer]
	run := func(ctx context.Context, info workflow.StepContext, s question) (workflow.Outcome[question], error) {
		var zero workflow.Outcome[question]
		if s.Depth < 0 || s.Depth > 2 || len(s.Path) > 32 {
			return zero, errors.New("research: invalid depth")
		}
		if info.TimedOut {
			return zero, errors.New("research: subtree timed out")
		}
		if s.Depth == 0 {
			s.Evidence = []string{s.Path}
			return workflow.Complete(s), nil
		}
		if info.HasEvent {
			rows, err := backend.Results(ctx, s.Group)
			if err != nil {
				return zero, err
			}
			if len(rows) != 2 {
				return zero, errors.New("research: missing subquestion")
			}
			for i, row := range rows {
				if row.Failed || row.Cancelled {
					return zero, errors.New("research: subquestion failed")
				}
				var a answer
				if err := codec.UnmarshalRecord(row.Payload, &a); err != nil {
					return zero, err
				}
				if row.Index != i || len(a.Leaves) != (1<<(s.Depth-1)) {
					return zero, errors.New("research: bad subtree")
				}
				for _, leaf := range a.Leaves {
					if !strings.HasPrefix(leaf, s.Path+string(rune('a'+i))) {
						return zero, errors.New("research: bad evidence lineage")
					}
				}
				s.Evidence = append(s.Evidence, a.Leaves...)
			}
			return workflow.Complete(s), nil
		}
		now := time.Now().UTC()
		s.Group = orchestration.NewGroup(info.JobID, info.Generation, info.ReplayCount, now.Add(time.Minute))
		candidates := []question{{Path: s.Path + "a", Depth: s.Depth - 1}, {Path: s.Path + "b", Depth: s.Depth - 1}}
		return orchestration.SpawnWait(ctx, backend, s.Group, info.Subject, now, s, node, candidates)
	}
	build := func(name string) (*workflow.Plan[question, answer], error) {
		return workflow.Build(workflow.Spec[question, answer]{Name: name, Version: "1", Start: "investigate", Result: func(q question) answer { return answer{q.Evidence} }, Steps: map[string]workflow.Step[question]{"investigate": {Run: run}}})
	}
	var err error
	node, err = build("research-node")
	if err != nil {
		return nil, nil, err
	}
	root, err := build("research-root")
	return root, node, err
}
func TestDeepResearchScenario(t *testing.T) {
	for _, backend := range []string{"sqlite", "postgres", "mysql", "redis"} {
		t.Run(backend, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
			defer cancel()
			f := exampletest.Open(t, ctx, backend, "deep_research")
			root, node, err := plans(f.Join)
			exampletest.Must(t, err)
			exampletest.Submit(t, ctx, f.Base, root, "root", question{Path: "q", Depth: 2})
			// Commit the first spawn, then rebuild the root and recursive child plan.
			jobs, err := f.Base.Claim(ctx, "research-root.*", "1", 1, time.Minute)
			exampletest.Must(t, err)
			if len(jobs) != 1 {
				t.Fatal(jobs)
			}
			h, err := root.Handler(f.Base)
			exampletest.Must(t, err)
			tr, err := h(ctx, jobs[0])
			exampletest.Must(t, err)
			exampletest.Must(t, f.Base.Apply(ctx, jobs[0], tr))
			root, node, err = plans(f.Join)
			exampletest.Must(t, err)
			rw, err := root.NewWorker(f.Base, f.Base, exampletest.Config(t, 1))
			exampletest.Must(t, err)
			// Only one recursive worker: parents must suspend rather than occupy it
			// waiting for their own children. This would deadlock in a blocking tree.
			nw, err := node.NewWorker(f.Child, f.Base, exampletest.Config(t, 1))
			exampletest.Must(t, err)
			start := time.Now()
			stop := exampletest.Start(t, ctx, rw, nw)
			defer stop()
			got := exampletest.Await(t, ctx, f.Base, root, "root")
			if strings.Join(got.Leaves, ",") != "qaa,qab,qba,qbb" {
				t.Fatal(got)
			}
			t.Logf("SCENARIO_REPORT scenario=deep-research backend=%s depth=2 leaves=%d elapsed=%s", backend, len(got.Leaves), time.Since(start))
		})
	}
}
