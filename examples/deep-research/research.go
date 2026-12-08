package main

import (
	"context"
	"errors"
	"strings"
	"time"

	codec "github.com/liangyt123/stepharbor/plugins/codec/record"
	"github.com/liangyt123/stepharbor/src/orchestration"
	"github.com/liangyt123/stepharbor/src/workflow"
)

type question struct {
	Path     string
	Depth    int
	Group    orchestration.Group
	Evidence []string
}
type answer struct{ Leaves []string }

func plans(backend orchestration.SpawnBackend) (*workflow.Plan[question, answer], *workflow.Plan[question, answer], error) {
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
		return workflow.Build(workflow.Spec[question, answer]{Codec: codec.RecordOptions{}, Name: name, Version: "1", Start: "investigate", Result: func(q question) answer { return answer{q.Evidence} }, Steps: map[string]workflow.Step[question]{"investigate": {Run: run}}})
	}
	var err error
	node, err = build("research-node")
	if err != nil {
		return nil, nil, err
	}
	root, err := build("research-root")
	return root, node, err
}
