package main

import (
	"context"
	"errors"
	"fmt"

	"github.com/liangyt123/stepharbor/plugins/artifact"
	recordcodec "github.com/liangyt123/stepharbor/plugins/codec/record"
	"github.com/liangyt123/stepharbor/src/dag"
	"github.com/liangyt123/stepharbor/src/rank"
	"github.com/liangyt123/stepharbor/src/recovery"
	"github.com/liangyt123/stepharbor/src/workflow"
)

type verificationNode struct {
	Kind string
	Ref  artifact.Ref
	Best evidence
}

type verificationResult struct {
	Evidence evidence
	Checked  int
	Verified bool
}

func verificationGraph(s investigation) ([]dag.Node[verificationNode], error) {
	if !s.Verified || len(s.History) < 2 || len(s.History) > 10 {
		return nil, errors.New("research: no verified search result")
	}
	nodes := make([]dag.Node[verificationNode], 0, len(s.History)+1)
	parents := make([]string, 0, len(s.History))
	for i, ref := range s.History {
		id := fmt.Sprintf("evidence-%d", i)
		nodes = append(nodes, dag.Node[verificationNode]{ID: id, Input: verificationNode{Kind: "artifact", Ref: ref}})
		parents = append(parents, id)
	}
	return append(nodes, dag.Node[verificationNode]{ID: "verify", Input: verificationNode{Kind: "verify", Best: s.Best}, DependsOn: parents}), nil
}

func verificationPlan(blobs artifact.Store) (*workflow.Plan[dag.Task[verificationNode, verificationResult], verificationResult], error) {
	type task = dag.Task[verificationNode, verificationResult]
	return workflow.Flow(recordcodec.RecordOptions{}, "evidence-verification", "1", func(t task) verificationResult {
		if t.Input.Kind == "artifact" {
			return verificationResult{Evidence: t.Input.Best, Checked: 1}
		}
		return verificationResult{Evidence: t.Input.Best, Checked: len(t.Parents), Verified: true}
	}, workflow.Transform("verify", func(ctx context.Context, t task) (task, error) {
		switch t.Input.Kind {
		case "artifact":
			report, err := artifact.ReadJSON[experimentReport](ctx, blobs, t.Input.Ref, 1<<20)
			if err != nil {
				return t, err
			}
			if report.Candidate < 0 || report.Candidate > 100000 || int64(report.Score) != int64(report.Candidate-7)*int64(report.Candidate-7) {
				return t, recovery.Permanent(errors.New("research: invalid fixture evidence"))
			}
			t.Input.Best = evidence{Candidate: report.Candidate, Score: report.Score, Artifact: t.Input.Ref}
		case "verify":
			if len(t.Parents) < 2 {
				return t, recovery.Permanent(errors.New("research: missing independent reproduction"))
			}
			candidates := make([]evidence, 0, len(t.Parents)-1)
			foundBest := false
			for i, parent := range t.Parents {
				if parent.ID != fmt.Sprintf("evidence-%d", i) || parent.Value.Checked != 1 {
					return t, recovery.Permanent(errors.New("research: invalid evidence identity"))
				}
				if i == len(t.Parents)-1 {
					break
				}
				e := parent.Value.Evidence
				if e == t.Input.Best {
					foundBest = true
				}
				candidates = append(candidates, e)
			}
			best := rank.TopK(candidates, 1, func(a, b evidence) bool {
				if a.Score == b.Score {
					return a.Candidate < b.Candidate
				}
				return a.Score < b.Score
			})[0]
			reproduced := t.Parents[len(t.Parents)-1].Value.Evidence
			if !foundBest || best.Candidate != t.Input.Best.Candidate || best.Score != t.Input.Best.Score || reproduced.Candidate != best.Candidate || reproduced.Score != best.Score {
				return t, recovery.Permanent(errors.New("research: verification mismatch"))
			}
		default:
			return t, recovery.Permanent(errors.New("research: unknown verification node"))
		}
		return t, nil
	}))
}
