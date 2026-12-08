package main

import (
	"context"
	"errors"

	"github.com/liangyt123/stepharbor/src/search"
)

func keyFor(c MatrixCase) matrixKey { return matrixKey{c.Stage, c.Environment, c.Case.ID} }

// matrixStrategy shares the ordinary Search runtime. An exhausted candidate
// budget or timed-out join is never a release authorization.
func matrixStrategy() search.Strategy[Pipeline, MatrixCase, MatrixResult] {
	return search.Strategy[Pipeline, MatrixCase, MatrixResult]{
		Generate: func(_ context.Context, p Pipeline, limit int) ([]MatrixCase, error) {
			if err := validatePipeline(p); err != nil {
				return nil, err
			}
			s := p.Stages[p.StageIndex]
			latest := map[matrixKey]MatrixResult{}
			for _, r := range p.History {
				latest[resultKey(r)] = r
			}
			var cases []MatrixCase
			for _, e := range s.Environments {
				for _, c := range s.Cases {
					m := MatrixCase{Stage: s.Name, Environment: e, Revision: p.Revision, Case: c, Attempt: 1, Deadline: p.Deadline}
					if prev, ok := latest[keyFor(m)]; ok {
						if !s.RetryInfrastructure || prev.Outcome != InfrastructureFailure || prev.Attempt != 1 {
							continue
						}
						m.Attempt = 2
					}
					cases = append(cases, m)
				}
			}
			if len(cases) > limit {
				return nil, errors.New("autotest: incomplete stage would exceed budget")
			}
			return cases, nil
		},
		Update: func(_ context.Context, p Pipeline, rows []search.Evaluation[MatrixCase, MatrixResult]) (Pipeline, error) {
			if err := validatePipeline(p); err != nil {
				return p, err
			}
			s := p.Stages[p.StageIndex]
			latest := map[matrixKey]MatrixResult{}
			for _, r := range p.History {
				latest[resultKey(r)] = r
			}
			for _, row := range rows {
				m, r := row.Candidate, row.Value
				if m.Stage != s.Name {
					return p, errors.New("autotest: wrong stage")
				}
				if row.Failed || row.Cancelled {
					// A lost workflow is not proof that a remote execution
					// stopped. Do not start a new logical attempt.
					r = MatrixResult{Stage: m.Stage, Environment: m.Environment, CaseID: m.Case.ID, Attempt: m.Attempt, Outcome: Unresolved, Detail: "execution requires reconciliation"}
				}
				if resultKey(r) != keyFor(m) || r.Attempt != m.Attempt {
					return p, errors.New("autotest: mismatched receipt")
				}
				if prev, ok := latest[resultKey(r)]; ok && prev.Attempt >= r.Attempt {
					return p, errors.New("autotest: repeated attempt")
				}
				p.History = append(p.History, r)
				latest[resultKey(r)] = r
			}
			p.ReleaseAllowed = false
			retry, blocked := false, false
			for _, e := range s.Environments {
				for _, c := range s.Cases {
					r, ok := latest[matrixKey{s.Name, e, c.ID}]
					switch {
					case ok && r.Outcome == Pass:
					case ok && r.Outcome == InfrastructureFailure && r.Attempt == 1 && s.RetryInfrastructure:
						retry = true
					default:
						blocked = true
					}
				}
			}
			if blocked {
				p.Done = true
				return p, nil
			}
			if retry {
				return p, nil
			}
			p.StageIndex++
			if p.StageIndex == len(p.Stages) {
				p.Done = true
				p.ReleaseAllowed = true
			}
			return p, nil
		},
		Stop: func(p Pipeline) bool { return p.Done },
	}
}
