package main

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/liangyt123/stepharbor/plugins/artifact"
	recordcodec "github.com/liangyt123/stepharbor/plugins/codec/record"
	"github.com/liangyt123/stepharbor/plugins/executor"
	"github.com/liangyt123/stepharbor/src/budget"
	"github.com/liangyt123/stepharbor/src/rank"
	"github.com/liangyt123/stepharbor/src/search"
	"github.com/liangyt123/stepharbor/src/workflow"
)

type hypothesis struct {
	Candidate int
	Ledger    string
	Deadline  time.Time
	Output    evidence
}
type evidence struct {
	Candidate, Score int
	Artifact         artifact.Ref
}
type investigation struct {
	Ledger   string
	Deadline time.Time
	Stage    int
	Best     evidence
	Verified bool
	Failed   int
	History  []artifact.Ref
}

func researchStrategy() search.Strategy[investigation, hypothesis, evidence] {
	return search.Strategy[investigation, hypothesis, evidence]{
		Generate: func(_ context.Context, s investigation, limit int) ([]hypothesis, error) {
			var candidates []int
			switch s.Stage {
			case 0:
				candidates = []int{0, 4, 8, 12, 16}
			case 1:
				candidates = []int{s.Best.Candidate - 2, s.Best.Candidate + 2}
			case 2:
				candidates = []int{s.Best.Candidate - 1, s.Best.Candidate + 1}
			case 3:
				candidates = []int{s.Best.Candidate} // independent execution ID
			default:
				return nil, nil
			}
			out := make([]hypothesis, 0, min(limit, len(candidates)))
			for _, n := range candidates {
				if n >= 0 && len(out) < limit {
					out = append(out, hypothesis{Candidate: n, Ledger: s.Ledger, Deadline: s.Deadline})
				}
			}
			return out, nil
		},
		Update: func(_ context.Context, s investigation, results []search.Evaluation[hypothesis, evidence]) (investigation, error) {
			candidates := make([]evidence, 0, len(results)+1)
			for _, r := range results {
				if r.Failed || r.Cancelled {
					s.Failed++
					continue
				}
				if r.Value.Candidate != r.Candidate.Candidate {
					return s, errors.New("wrong experiment identity")
				}
				candidates = append(candidates, r.Value)
				s.History = append(s.History, r.Value.Artifact)
			}
			if len(candidates) == 0 {
				return s, errors.New("no successful experiments")
			}
			if s.Stage == 3 {
				s.Verified = candidates[0].Candidate == s.Best.Candidate && candidates[0].Score == s.Best.Score
			} else {
				if s.Stage > 0 {
					candidates = append(candidates, s.Best)
				}
				s.Best = rank.TopK(candidates, 1, func(a, b evidence) bool {
					if a.Score == b.Score {
						return a.Candidate < b.Candidate
					}
					return a.Score < b.Score
				})[0]
			}
			s.Stage++
			return s, nil
		},
		Stop: func(s investigation) bool { return s.Verified },
	}
}

// External execution identity is stable across queue lease retries. The
// ledger closes only after a confirmed terminal status. A replay of a
// settled receipt uses Inspect, never launches work again.
func researchChild(ledger budget.Store, exec executor.Executor, blobs artifact.Store) (*workflow.Plan[hypothesis, evidence], error) {
	return workflow.Build(workflow.Spec[hypothesis, evidence]{Codec: recordcodec.RecordOptions{}, Name: "research-evaluation", Version: "1", Start: "execute", Result: func(s hypothesis) evidence { return s.Output },
		Steps: map[string]workflow.Step[hypothesis]{"execute": {Run: func(ctx context.Context, info workflow.StepContext, s hypothesis) (workflow.Outcome[hypothesis], error) {
			var zero workflow.Outcome[hypothesis]
			id := executor.ExecutionID(info.JobID)
			units := budget.Units{Experiments: 1}
			reservation, err := ledger.Reserve(ctx, s.Ledger, id, units)
			if err != nil {
				return zero, err
			}
			var status executor.Status
			switch reservation.State {
			case budget.Reserved:
				status, err = executor.SubmitConfirmed(ctx, exec, executor.Spec{ID: id, Kind: "quadratic", Parameter: strconv.Itoa(s.Candidate), Deadline: s.Deadline})
			case budget.Settled:
				status, err = executor.InspectConfirmed(ctx, exec, id)
			default:
				return zero, budget.ErrClosed
			}
			if err != nil {
				return zero, err
			} // Unknown execution: retain held units.
			if !status.State.Terminal() {
				return zero, errors.New("fixture execution is not terminal")
			}
			// A terminal attempted execution consumes one experiment even if failed.
			if _, err := ledger.Settle(ctx, s.Ledger, id, units); err != nil {
				return zero, err
			}
			if status.State != executor.Succeeded || len(status.Output) != 1 {
				return zero, fmt.Errorf("experiment %s", status.State)
			}
			report, err := artifact.ReadJSON[experimentReport](ctx, blobs, status.Output[0], 1<<20)
			if err != nil {
				return zero, err
			}
			if report.Candidate != s.Candidate {
				return zero, errors.New("artifact candidate mismatch")
			}
			s.Output = evidence{report.Candidate, report.Score, status.Output[0]}
			return workflow.Complete(s), nil
		}}},
	})
}
