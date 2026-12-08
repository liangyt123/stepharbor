package main

import (
	"context"
	"errors"
	"fmt"

	recordcodec "github.com/liangyt123/stepharbor/plugins/codec/record"
	"github.com/liangyt123/stepharbor/src/dag"
	"github.com/liangyt123/stepharbor/src/recovery"
	"github.com/liangyt123/stepharbor/src/search"
	"github.com/liangyt123/stepharbor/src/workflow"
)

type matrixNode struct {
	Kind  string
	Case  MatrixCase
	Retry bool
}

type matrixNodeResult struct {
	Report *MatrixResult
	Retry  []string
}

func matrixGraph(p Pipeline) []dag.Node[matrixNode] {
	var nodes []dag.Node[matrixNode]
	var previous []string
	for i, stage := range p.Stages {
		prefix := fmt.Sprintf("s%d", i)
		var first []string
		var attempts []MatrixCase
		for _, env := range stage.Environments {
			for _, c := range stage.Cases {
				id := fmt.Sprintf("%s-case%d-a1", prefix, len(first))
				m := MatrixCase{Stage: stage.Name, Environment: env, Revision: p.Revision, Case: c, Attempt: 1, Deadline: p.Deadline}
				nodes = append(nodes, dag.Node[matrixNode]{ID: id, Input: matrixNode{Kind: "case", Case: m}, DependsOn: previous})
				first = append(first, id)
				attempts = append(attempts, m)
			}
		}
		finalDeps := append([]string(nil), first...)
		if stage.RetryInfrastructure {
			check := prefix + "-retry-gate"
			nodes = append(nodes, dag.Node[matrixNode]{ID: check, Input: matrixNode{Kind: "retry-gate"}, DependsOn: first})
			for j, m := range attempts {
				m.Attempt = 2
				id := fmt.Sprintf("%s-case%d-a2", prefix, j)
				nodes = append(nodes, dag.Node[matrixNode]{ID: id, Input: matrixNode{Kind: "case", Case: m, Retry: true}, DependsOn: []string{check, first[j]}})
				finalDeps = append(finalDeps, id)
			}
		}
		gate := prefix + "-release"
		nodes = append(nodes, dag.Node[matrixNode]{ID: gate, Input: matrixNode{Kind: "release"}, DependsOn: finalDeps})
		previous = []string{gate}
	}
	return nodes
}

type matrixTask = dag.Task[matrixNode, matrixNodeResult]

func matrixGraphPlan(child *workflow.Plan[MatrixCase, MatrixResult]) (*workflow.Plan[matrixTask, matrixNodeResult], error) {
	// Preserve the original runner protocol, including durable waits. Each
	// possible infrastructure retry has a distinct ordinary queue job ID.
	type state = matrixTask
	return workflow.Build(workflow.Spec[state, matrixNodeResult]{Codec: recordcodec.RecordOptions{}, Name: "matrix-graph-node", Version: "1", Start: "run",
		Result: func(t state) matrixNodeResult {
			if t.Input.Kind == "case" {
				if t.Input.Case.Result.Attempt == 0 {
					return matrixNodeResult{}
				}
				r := t.Input.Case.Result
				return matrixNodeResult{Report: &r}
			}
			out := matrixNodeResult{}
			if t.Input.Kind == "retry-gate" {
				for _, parent := range t.Parents {
					if parent.Value.Report != nil && parent.Value.Report.Outcome == InfrastructureFailure {
						out.Retry = append(out.Retry, parent.ID)
					}
				}
			}
			return out
		},
		Steps: map[string]workflow.Step[state]{"run": {Run: func(ctx context.Context, info workflow.StepContext, t state) (workflow.Outcome[state], error) {
			var zero workflow.Outcome[state]
			switch t.Input.Kind {
			case "case":
				if t.Input.Retry {
					if len(t.Parents) != 2 {
						return zero, recovery.Permanent(errors.New("autotest: missing retry parents"))
					}
					allowed := false
					for _, id := range t.Parents[0].Value.Retry {
						if id == t.Parents[1].ID {
							allowed = true
						}
					}
					if !allowed {
						return workflow.Complete(t), nil
					}
				}
				out, err := child.Execute(ctx, child.Start(), info, t.Input.Case)
				if err != nil {
					return zero, err
				}
				t.Input.Case = out.State
				if out.Wait != nil {
					return workflow.Wait(t, out.Wait.Key, out.Wait.Deadline), nil
				}
				if !out.Complete {
					return zero, recovery.Permanent(errors.New("autotest: unexpected runner transition"))
				}
				return workflow.Complete(t), nil
			case "retry-gate", "release":
				latest := map[matrixKey]MatrixResult{}
				for _, parent := range t.Parents {
					if parent.Value.Report == nil {
						if t.Input.Kind == "retry-gate" {
							return zero, recovery.Permanent(errors.New("autotest: missing first attempt"))
						}
						continue
					}
					r := *parent.Value.Report
					key := resultKey(r)
					if old, exists := latest[key]; !exists || old.Attempt < r.Attempt {
						latest[key] = r
					}
				}
				if len(latest) == 0 {
					return zero, recovery.Permanent(errors.New("autotest: missing stage evidence"))
				}
				for _, r := range latest {
					if r.Outcome == Pass || t.Input.Kind == "retry-gate" && r.Outcome == InfrastructureFailure && r.Attempt == 1 {
						continue
					}
					return zero, recovery.Permanent(errors.New("autotest: release gate blocked"))
				}
				return workflow.Complete(t), nil
			default:
				return zero, recovery.Permanent(errors.New("autotest: unknown graph node"))
			}
		}}},
	})
}

// Preserve the public report contract. The graph itself, not this projection,
// is authoritative for admission and stage success. Skipped retry placeholders
// never count as executed tests.
func matrixGraphReport(p Pipeline, result dag.Result[matrixNodeResult]) search.State[Pipeline, MatrixCase] {
	specs := matrixGraph(p)
	report := search.State[Pipeline, MatrixCase]{Data: p, Status: search.Converged}
	for i, row := range result.Nodes {
		spec := specs[i]
		if spec.Input.Kind == "release" && row.Status == dag.Succeeded {
			report.Data.StageIndex++
		}
		if spec.Input.Kind != "case" {
			continue
		}
		if value, ok := result.Values[row.ID]; ok && value.Report != nil {
			report.Data.History = append(report.Data.History, *value.Report)
		} else if row.Status == dag.Failed || row.Status == dag.Cancelled {
			m := spec.Input.Case
			report.Data.History = append(report.Data.History, MatrixResult{Stage: m.Stage, Environment: m.Environment, CaseID: m.Case.ID, Attempt: m.Attempt, Outcome: Unresolved, Detail: "execution requires reconciliation"})
		}
	}
	report.Issued = len(report.Data.History)
	rounds := map[string]bool{}
	for _, r := range report.Data.History {
		rounds[fmt.Sprintf("%s/%d", r.Stage, r.Attempt)] = true
	}
	report.Round = len(rounds)
	report.Data.Done = result.Done()
	report.Data.ReleaseAllowed = result.Done() && report.Data.StageIndex == len(p.Stages)
	return report
}
