package workflow

import "sort"

// ExecutionEdge describes a declared control-flow edge. InlineEligible
// describes permission under ReplaySafe, not a promise to skip a checkpoint.
type ExecutionEdge struct {
	From, To       string
	InlineEligible bool
}

// ExecutionPlan describes the validated graph and existing execution policy.
// Dynamic outcomes, cancellation, and the per-claim limit remain authoritative.
type ExecutionPlan struct {
	MaxInlineSteps int
	Edges          []ExecutionEdge
}

func analyzeExecution[S any](steps map[string]Step[S], limit int) ExecutionPlan {
	plan := ExecutionPlan{MaxInlineSteps: limit}
	for name, step := range steps {
		for _, next := range step.Next {
			target := steps[next]
			plan.Edges = append(plan.Edges, ExecutionEdge{
				From: name, To: next,
				InlineEligible: limit > 1 && step.ReplaySafe && target.ReplaySafe,
			})
		}
	}
	sort.Slice(plan.Edges, func(i, j int) bool {
		a, b := plan.Edges[i], plan.Edges[j]
		if a.From != b.From {
			return a.From < b.From
		}
		return a.To < b.To
	})
	return plan
}

// ExecutionPlan returns a snapshot of the static execution analysis. It does
// not rewrite logical steps, retry boundaries, or the runtime chaining policy.
func (p *Plan[S, R]) ExecutionPlan() ExecutionPlan {
	plan := p.execution
	plan.Edges = append([]ExecutionEdge(nil), plan.Edges...)
	return plan
}
