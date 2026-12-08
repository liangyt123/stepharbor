package main

import (
	"context"
	"errors"
	"strings"
	"time"

	recordcodec "github.com/liangyt123/stepharbor/plugins/codec/record"
	"github.com/liangyt123/stepharbor/src/search"
	"github.com/liangyt123/stepharbor/src/workflow"
)

type proposal struct {
	Text   string
	Role   string
	Result verdict
}
type verdict struct {
	Role, Feedback string
	Approved       bool
}
type discussion struct {
	Round    int
	Draft    string
	Feedback []string
	Approved bool
}

func reviewLimits() search.Limits {
	return search.Limits{MaxRounds: 2, MaxPerRound: 2, MaxCandidates: 4, RoundTimeout: 20 * time.Second}
}

func reviewSetup() (search.Strategy[discussion, proposal, verdict], *workflow.Plan[proposal, verdict], error) {
	child, err := workflow.Build(workflow.Spec[proposal, verdict]{Codec: recordcodec.RecordOptions{}, Name: "agent-role", Version: "1", Start: "review", Result: func(p proposal) verdict { return p.Result }, Steps: map[string]workflow.Step[proposal]{"review": {Run: func(_ context.Context, _ workflow.StepContext, p proposal) (workflow.Outcome[proposal], error) {
		required := map[string]string{"correctness": "tests", "risk": "rollback"}
		term, ok := required[p.Role]
		if !ok {
			return workflow.Outcome[proposal]{}, errors.New("unknown review role")
		}
		p.Result = verdict{Role: p.Role, Approved: strings.Contains(p.Text, term)}
		if !p.Result.Approved {
			p.Result.Feedback = term
		}
		return workflow.Complete(p), nil
	}}}})
	if err != nil {
		return search.Strategy[discussion, proposal, verdict]{}, nil, err
	}
	strategy := search.Strategy[discussion, proposal, verdict]{
		Generate: func(_ context.Context, s discussion, limit int) ([]proposal, error) {
			if limit < 2 {
				return nil, errors.New("review quorum cannot fit budget")
			}
			return []proposal{{Text: s.Draft, Role: "correctness"}, {Text: s.Draft, Role: "risk"}}, nil
		},
		Update: func(_ context.Context, s discussion, rows []search.Evaluation[proposal, verdict]) (discussion, error) {
			if len(rows) != 2 {
				return s, errors.New("incomplete review")
			}
			all := true
			for _, r := range rows {
				if r.Failed || r.Cancelled || r.Candidate.Role != r.Value.Role {
					return s, errors.New("review failed")
				}
				if !r.Value.Approved {
					all = false
					s.Feedback = append(s.Feedback, r.Value.Feedback)
					s.Draft += "; " + r.Value.Feedback
				}
			}
			s.Round++
			s.Approved = all
			return s, nil
		},
		Stop: func(s discussion) bool { return s.Approved },
	}
	return strategy, child, nil
}
