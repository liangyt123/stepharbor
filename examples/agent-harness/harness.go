package main

import (
	"context"
	"time"

	"github.com/liangyt123/stepharbor/plugins/harness"
	"github.com/liangyt123/stepharbor/src/workflow"
)

func buildHarness(model harness.Model, tool harness.Tool, ask harness.ApprovalRequest, timeout time.Duration) (*workflow.Plan[harness.AgentState, harness.AgentResult], error) {
	return harness.Build(harness.Config{
		Name: "agent", Version: "2", Model: model, Tool: tool,
		Tools: map[string]bool{"lookup": false, "publish": true},
		Ask:   ask, ApprovalTimeout: timeout,
	})
}

// MockModel performs two tool calls and then answers. It is deliberately
// deterministic and uses no network or API key.
type MockModel struct{}

func (MockModel) Next(_ context.Context, s harness.AgentState) (harness.Action, error) {
	switch len(s.History) {
	case 0:
		return harness.Action{Kind: "lookup", Input: s.Task}, nil
	case 1:
		return harness.Action{Kind: "publish", Input: s.History[0]}, nil
	default:
		return harness.Action{Kind: "answer", Input: s.History[len(s.History)-1]}, nil
	}
}
