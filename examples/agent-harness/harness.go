package main

import (
	"context"
	"time"

	"stepharbor/plugins/harness"
	"stepharbor/src/workflow"
)

// Local aliases keep the demo's model, tool and test signatures readable.
// State and execution semantics have a single owner in the harness plugin.
type (
	Model           = harness.Model
	Action          = harness.Action
	Tool            = harness.Tool
	AgentState      = harness.AgentState
	AgentResult     = harness.AgentResult
	ApprovalRequest = harness.ApprovalRequest
)

func buildHarness(model Model, tool Tool, ask ApprovalRequest, timeout time.Duration) (*workflow.Plan[AgentState, AgentResult], error) {
	return harness.Build(harness.Config{
		Name: "agent", Version: "1", Model: model, Tool: tool,
		Tools: map[string]bool{"lookup": false, "publish": true},
		Ask:   ask, ApprovalTimeout: timeout,
	})
}

// MockModel performs two tool calls and then answers. It is deliberately
// deterministic and uses no network or API key.
type MockModel struct{}

func (MockModel) Next(_ context.Context, s AgentState) (Action, error) {
	switch len(s.History) {
	case 0:
		return Action{Kind: "lookup", Input: s.Task}, nil
	case 1:
		return Action{Kind: "publish", Input: s.History[0]}, nil
	default:
		return Action{Kind: "answer", Input: s.History[len(s.History)-1]}, nil
	}
}
