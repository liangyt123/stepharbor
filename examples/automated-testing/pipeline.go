package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"time"

	"stepharbor/plugins/artifact"
	"stepharbor/plugins/executor"
	"stepharbor/src/search"
	"stepharbor/src/workflow"
)

// Outcome distinguishes an assertion from the execution infrastructure.
type Outcome string

const (
	Pass                  Outcome = "pass"
	AssertionFailure      Outcome = "assertion_failure"
	InfrastructureFailure Outcome = "infrastructure_failure"
	Unresolved            Outcome = "unresolved"
)

type TestCase struct {
	ID, Input string
	Want      int
}

// Stage is a release gate. Every case/environment pair must pass before
// the next stage is admitted. A bounded infrastructure retry is optional
// only for an explicitly classified, terminal execution.
type Stage struct {
	Name                string
	Environments        []string
	Cases               []TestCase
	RetryInfrastructure bool
}

type MatrixCase struct {
	Stage, Environment, Revision string
	Case                         TestCase
	Attempt                      int
	Deadline                     time.Time
	Result                       MatrixResult
}

type MatrixResult struct {
	Stage, Environment, CaseID string
	Attempt                    int
	ExecutionID                string
	Outcome                    Outcome
	Detail                     string
	Evidence                   artifact.Ref
}

type Pipeline struct {
	Revision             string
	Deadline             time.Time
	Stages               []Stage
	StageIndex           int
	History              []MatrixResult
	Done, ReleaseAllowed bool
}

// Request is a trusted runner protocol, not a command or shell expression.
type Request struct {
	Revision, JobID, CallbackKey string
	Case                         MatrixCase
}

// Evidence is the immutable report returned by an isolated runner.
// A successful executor status means the runner produced a report,
// not that its assertions passed.
type Evidence struct {
	ExecutionID string
	Outcome     Outcome
	Detail      string
}

func validatePipeline(p Pipeline) error {
	if p.Revision == "" || len(p.Revision) > 128 || p.Deadline.IsZero() ||
		len(p.Stages) == 0 || len(p.Stages) > 8 || p.StageIndex < 0 || p.StageIndex >= len(p.Stages) {
		return errors.New("autotest: invalid pipeline")
	}
	stages := map[string]bool{}
	for _, s := range p.Stages {
		if !executor.ValidID(s.Name) || stages[s.Name] || len(s.Environments) == 0 || len(s.Cases) == 0 || len(s.Environments)*len(s.Cases) > 64 {
			return errors.New("autotest: invalid stage")
		}
		stages[s.Name] = true
		envs, ids := map[string]bool{}, map[string]bool{}
		for _, e := range s.Environments {
			if !executor.ValidID(e) || envs[e] {
				return errors.New("autotest: invalid environment")
			}
			envs[e] = true
		}
		for _, c := range s.Cases {
			if !executor.ValidID(c.ID) || ids[c.ID] || len(c.Input) > 1024 {
				return errors.New("autotest: invalid case")
			}
			ids[c.ID] = true
		}
	}
	return nil
}

type matrixKey struct{ Stage, Environment, ID string }

func keyFor(c MatrixCase) matrixKey      { return matrixKey{c.Stage, c.Environment, c.Case.ID} }
func resultKey(r MatrixResult) matrixKey { return matrixKey{r.Stage, r.Environment, r.CaseID} }

// MatrixStrategy shares the ordinary Search runtime. An exhausted candidate
// budget or timed-out join is never a release authorization.
func MatrixStrategy() search.Strategy[Pipeline, MatrixCase, MatrixResult] {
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

// ReleaseGate also checks the outer search outcome. A search can terminate
// without invoking Update (timeout, exhausted budget or no candidates).
func ReleaseGate(r search.State[Pipeline, MatrixCase]) bool {
	return r.Status == search.Converged && r.Data.Done && r.Data.ReleaseAllowed && r.Data.StageIndex == len(r.Data.Stages) && len(r.Pending) == 0
}

// MatrixChild connects an allowlisted remote test runner to durable
// waits. The caller supplies an immutable revision and absolute deadline
// before enqueue; job IDs are unique across independent pipeline runs.
func MatrixChild(runner executor.Executor, blobs artifact.Store) (*workflow.Plan[MatrixCase, MatrixResult], error) {
	if runner == nil || blobs == nil {
		return nil, errors.New("autotest: missing runner configuration")
	}
	run := func(ctx context.Context, info workflow.StepContext, m MatrixCase) (workflow.Outcome[MatrixCase], error) {
		var zero workflow.Outcome[MatrixCase]
		id := fmt.Sprintf("%x", sha256.Sum256([]byte(info.JobID)))
		key := workflow.CallbackKey(info.JobID, "run", info.Generation, info.ReplayCount)
		result := MatrixResult{Stage: m.Stage, Environment: m.Environment, CaseID: m.Case.ID, Attempt: m.Attempt, ExecutionID: id}
		finish := func(status Outcome, detail string) (workflow.Outcome[MatrixCase], error) {
			result.Outcome, result.Detail = status, detail
			m.Result = result
			return workflow.Complete(m), nil
		}
		if m.Revision == "" || m.Deadline.IsZero() || m.Attempt < 1 || m.Attempt > 2 {
			return zero, errors.New("autotest: invalid matrix attempt")
		}
		if info.TimedOut {
			return finish(Unresolved, "remote deadline elapsed; reconcile execution")
		}
		var status executor.Status
		var err error
		if info.WaitKey != "" {
			if info.WaitKey != key || !info.HasEvent {
				return zero, errors.New("autotest: invalid callback visit")
			}
			// The callback is only a wake-up hint; inspect the trusted
			// executor rather than accepting a caller-supplied verdict.
			status, err = runner.Inspect(ctx, id)
		} else {
			if !time.Now().Before(m.Deadline) {
				return finish(Unresolved, "deadline elapsed before submit")
			}
			raw, e := json.Marshal(Request{Revision: m.Revision, JobID: info.JobID, CallbackKey: key, Case: m})
			if e != nil {
				return zero, e
			}
			status, err = runner.Submit(ctx, executor.Spec{ID: id, Kind: "regression-check", Parameter: string(raw), Deadline: m.Deadline})
		}
		if err != nil {
			return zero, err
		} // queue retry uses the same execution ID
		if err = status.Validate(id); err != nil {
			return zero, err
		}
		if !status.State.Terminal() {
			if info.HasEvent {
				return finish(Unresolved, "callback did not resolve execution")
			}
			return workflow.Wait(m, key, m.Deadline), nil
		}
		if status.State != executor.Succeeded || len(status.Output) != 1 {
			return finish(Unresolved, "runner did not produce a confirmed test report")
		}
		ref := status.Output[0]
		reader, err := blobs.Open(ctx, ref)
		if err != nil {
			return zero, err
		}
		defer reader.Close()
		raw, err := io.ReadAll(io.LimitReader(reader, 16385))
		if err != nil {
			return zero, err
		}
		var evidence Evidence
		if len(raw) > 16384 || json.Unmarshal(raw, &evidence) != nil || evidence.ExecutionID != id || len(evidence.Detail) > 4096 {
			return zero, errors.New("autotest: invalid runner evidence")
		}
		switch evidence.Outcome {
		case Pass, AssertionFailure, InfrastructureFailure:
		default:
			return zero, errors.New("autotest: invalid runner outcome")
		}
		result.Evidence = ref
		return finish(evidence.Outcome, evidence.Detail)
	}
	return workflow.Build(workflow.Spec[MatrixCase, MatrixResult]{Name: "matrix-check", Version: "1", Start: "run", Result: func(m MatrixCase) MatrixResult { return m.Result }, Steps: map[string]workflow.Step[MatrixCase]{"run": {Run: run}}})
}
