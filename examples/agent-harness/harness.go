package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"stepharbor/src/workflow"
)

// Model proposes actions; the harness, not the model, owns permissions,
// loop limits, durable state and tool execution.
type Model interface {
	Next(context.Context, AgentState) (Action, error)
}

type Action struct {
	Kind  string
	Input string
}

type Tool interface {
	// Execute must deduplicate durable idempotency keys, including after
	// process restart. A key must not be reused with different input.
	Execute(context.Context, string, Action) (string, error)
}

type AgentState struct {
	Task             string
	MaxTurns         int
	Turns            int
	Pending          Action
	History          []string
	ApprovalRequired bool
	Status           string
	Answer           string
}

type AgentResult struct {
	Status  string
	Answer  string
	Turns   int
	History []string
}

type ApprovalRequest func(context.Context, string, string, Action) error

func buildHarness(model Model, tool Tool, ask ApprovalRequest, timeout time.Duration) (*workflow.Plan[AgentState, AgentResult], error) {
	if model == nil || tool == nil || ask == nil || timeout <= 0 {
		return nil, errors.New("invalid harness configuration")
	}
	return workflow.Build(workflow.Spec[AgentState, AgentResult]{
		Name: "agent", Version: "1", Start: "model",
		Result: func(s AgentState) AgentResult { return AgentResult{s.Status, s.Answer, s.Turns, s.History} },
		Steps: map[string]workflow.Step[AgentState]{
			"model": {Next: []string{"tool", "approval"}, Run: func(ctx context.Context, _ workflow.StepContext, s AgentState) (workflow.Outcome[AgentState], error) {
				if s.MaxTurns < 1 || s.MaxTurns > 32 || len(s.Task) > 8192 {
					return workflow.Outcome[AgentState]{}, errors.New("invalid agent budget or task")
				}
				if s.Turns >= s.MaxTurns {
					s.Status = "budget-exhausted"
					return workflow.Complete(s), nil
				}
				a, err := model.Next(ctx, s)
				if err != nil {
					return workflow.Outcome[AgentState]{}, err
				}
				if len(a.Input) > 8192 {
					return workflow.Outcome[AgentState]{}, errors.New("model action exceeds input limit")
				}
				s.Turns++
				switch a.Kind {
				case "answer":
					s.Status, s.Answer = "completed", a.Input
					return workflow.Complete(s), nil
				case "lookup":
					s.Pending = a
					return workflow.GoTo(s, "tool"), nil
				case "publish":
					s.Pending = a
					// Every publish requires explicit approval. Model output
					// cannot bypass this rule or change the pending action.
					return workflow.GoTo(s, "approval"), nil
				default:
					s.Status = "blocked"
					return workflow.Complete(s), nil
				}
			}},
			"approval": {Next: []string{"tool"}, Async: &workflow.Async[AgentState]{
				Timeout: timeout,
				Start: func(ctx context.Context, step workflow.StepContext, s AgentState, key string) error {
					return ask(ctx, step.JobID, key, s.Pending)
				},
				OnEvent: func(_ context.Context, _ workflow.StepContext, s AgentState, payload []byte) (workflow.Outcome[AgentState], error) {
					var decision struct{ Approved *bool }
					if err := json.Unmarshal(payload, &decision); err != nil {
						return workflow.Outcome[AgentState]{}, err
					}
					if decision.Approved == nil {
						return workflow.Outcome[AgentState]{}, errors.New("approval requires an explicit decision")
					}
					if !*decision.Approved {
						s.Status = "denied"
						return workflow.Complete(s), nil
					}
					s.ApprovalRequired = true
					return workflow.Continue(s), nil
				},
				OnTimeout: func(_ context.Context, _ workflow.StepContext, s AgentState) (workflow.Outcome[AgentState], error) {
					s.Status = "approval-timeout"
					return workflow.Complete(s), nil
				},
			}},
			"tool": {Next: []string{"model"}, Run: func(ctx context.Context, step workflow.StepContext, s AgentState) (workflow.Outcome[AgentState], error) {
				if s.Pending.Kind != "lookup" && !(s.Pending.Kind == "publish" && s.ApprovalRequired) {
					return workflow.Outcome[AgentState]{}, errors.New("tool action not authorized")
				}
				// Stable across lease expiry, retries and operator replay of
				// the same checkpoint; distinct logical turns use new keys.
				key := fmt.Sprintf("%s:tool:%d", step.JobID, s.Turns)
				output, err := tool.Execute(ctx, key, s.Pending)
				if err != nil {
					return workflow.Outcome[AgentState]{}, err
				}
				if len(output) > 8192 {
					return workflow.Outcome[AgentState]{}, errors.New("tool output exceeds limit")
				}
				s.History = append(s.History, output)
				s.Pending = Action{}
				s.ApprovalRequired = false
				return workflow.Continue(s), nil
			}},
		},
	})
}

// MockModel performs two tool calls and then answers. It is deliberately
// deterministic and uses no network or API key.
type MockModel struct{}

func (MockModel) Next(_ context.Context, s AgentState) (Action, error) {
	switch len(s.History) {
	case 0:
		return Action{"lookup", s.Task}, nil
	case 1:
		return Action{"publish", s.History[0]}, nil
	default:
		return Action{"answer", s.History[len(s.History)-1]}, nil
	}
}
