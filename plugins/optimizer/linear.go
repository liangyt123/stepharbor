// Package optimizer provides optional, conservative execution policies.
// It never owns workflow execution or grants new inline permissions.
package optimizer

import "github.com/liangyt123/stepharbor/src/workflow"

// Linear preserves checkpoints at branching and converging edges. A zero
// limit keeps the configured claim limit. This is an opt-in tradeoff:
// more checkpoints can reduce replay scope but increase persistence.
func Linear(limit int) workflow.InlinePolicy {
	return func(plan workflow.ExecutionPlan) (workflow.InlineProposal, error) {
		incoming := make(map[string]int)
		outgoing := make(map[string]int)
		for _, edge := range plan.Edges {
			incoming[edge.To]++
			outgoing[edge.From]++
		}
		proposal := workflow.InlineProposal{MaxInlineSteps: limit}
		for _, edge := range plan.Edges {
			if edge.InlineEligible && (outgoing[edge.From] > 1 || incoming[edge.To] > 1) {
				proposal.Checkpoints = append(proposal.Checkpoints, workflow.CheckpointEdge{From: edge.From, To: edge.To})
			}
		}
		return proposal, nil
	}
}
