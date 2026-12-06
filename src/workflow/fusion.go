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

type edgeKey struct {
	from, to string
}

// compiledExecution is private and immutable after Build. The inspection
// snapshot and fast lookup are compiled from the same validated edges.
type compiledExecution struct {
	plan   ExecutionPlan
	inline map[edgeKey]struct{}
}

func (c compiledExecution) canInline(from, to string) bool {
	_, ok := c.inline[edgeKey{from, to}]
	return ok
}

func analyzeExecution[S any](steps map[string]Step[S], limit int) compiledExecution {
	plan := ExecutionPlan{MaxInlineSteps: limit}
	var inline map[edgeKey]struct{}
	for name, step := range steps {
		for _, next := range step.Next {
			target := steps[next]
			eligible := limit > 1 && step.ReplaySafe && target.ReplaySafe
			plan.Edges = append(plan.Edges, ExecutionEdge{From: name, To: next, InlineEligible: eligible})
			if eligible {
				if inline == nil {
					inline = make(map[edgeKey]struct{})
				}
				inline[edgeKey{name, next}] = struct{}{}
			}
		}
	}
	sort.Slice(plan.Edges, func(i, j int) bool {
		a, b := plan.Edges[i], plan.Edges[j]
		if a.From != b.From {
			return a.From < b.From
		}
		return a.To < b.To
	})
	return compiledExecution{plan: plan, inline: inline}
}

// ExecutionPlan returns a snapshot of the static execution analysis. It does
// not rewrite logical steps, retry boundaries, or the runtime chaining policy.
// The same compiled edge permissions drive runtime inline execution.
func (p *Plan[S, R]) ExecutionPlan() ExecutionPlan {
	plan := p.execution.plan
	plan.Edges = append([]ExecutionEdge(nil), plan.Edges...)
	return plan
}
