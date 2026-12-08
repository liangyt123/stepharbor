// Package harness composes a bounded agent loop using durable workflow steps.
package harness

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	recordcodec "github.com/liangyt123/stepharbor/plugins/codec/record"
	"github.com/liangyt123/stepharbor/src/workflow"
)

// Model proposes actions; the harness owns permissions and execution.
type Model interface {
	Next(context.Context, AgentState) (Action, error)
}

type Action struct {
	Kind  string
	Input string
}

type Tool interface {
	// Execute must deduplicate durable keys, including after restart.
	// A key must not be reused with different input.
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

// Config declares a versioned workflow and an explicit tool allowlist.
// A true map value requires approval; a false value permits direct execution.
// Unknown tools are blocked. Keep policy stable for a workflow version.
type Config struct {
	Name, Version   string
	Model           Model
	Tool            Tool
	Tools           map[string]bool
	Ask             ApprovalRequest
	ApprovalTimeout time.Duration
}

// Build returns a plan for the existing runtime, not a new agent scheduler.
func Build(cfg Config) (*workflow.Plan[AgentState, AgentResult], error) {
	if cfg.Model == nil || cfg.Tool == nil || cfg.Ask == nil || cfg.ApprovalTimeout <= 0 || len(cfg.Tools) == 0 {
		return nil, errors.New("invalid harness configuration")
	}
	tools := make(map[string]bool, len(cfg.Tools))
	for name, approval := range cfg.Tools {
		if name == "" || name == "answer" {
			return nil, errors.New("invalid or reserved tool name")
		}
		tools[name] = approval
	}
	return workflow.Build(workflow.Spec[AgentState, AgentResult]{Codec: recordcodec.RecordOptions{}, Name: cfg.Name, Version: cfg.Version, Start: "model",
		Result: func(s AgentState) AgentResult { return AgentResult{s.Status, s.Answer, s.Turns, s.History} },
		Steps: map[string]workflow.Step[AgentState]{
			"model": {Next: []string{"tool", "approval"}, Run: func(ctx context.Context, _ workflow.StepContext, s AgentState) (workflow.Outcome[AgentState], error) {
				if s.MaxTurns < 1 || s.MaxTurns > 32 || s.Turns < 0 || len(s.Task) > 8192 {
					return workflow.Outcome[AgentState]{}, errors.New("invalid agent budget or task")
				}
				if s.Turns >= s.MaxTurns {
					s.Status = "budget-exhausted"
					return workflow.Complete(s), nil
				}
				a, err := cfg.Model.Next(ctx, s)
				if err != nil {
					return workflow.Outcome[AgentState]{}, err
				}
				if len(a.Input) > 8192 {
					return workflow.Outcome[AgentState]{}, errors.New("model action exceeds input limit")
				}
				s.Turns++
				if a.Kind == "answer" {
					s.Status, s.Answer = "completed", a.Input
					return workflow.Complete(s), nil
				}
				approval, allowed := tools[a.Kind]
				if !allowed {
					s.Status = "blocked"
					return workflow.Complete(s), nil
				}
				s.Pending = a
				s.ApprovalRequired = false
				if approval {
					return workflow.GoTo(s, "approval"), nil
				}
				return workflow.GoTo(s, "tool"), nil
			}},
			"approval": {Next: []string{"tool"}, Async: &workflow.Async[AgentState]{
				Timeout: cfg.ApprovalTimeout,
				Start: func(ctx context.Context, step workflow.StepContext, s AgentState, key string) error {
					return cfg.Ask(ctx, step.JobID, key, s.Pending)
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
				approval, allowed := tools[s.Pending.Kind]
				if !allowed || (approval && !s.ApprovalRequired) {
					return workflow.Outcome[AgentState]{}, errors.New("tool action not authorized")
				}
				key := fmt.Sprintf("%s:tool:%d", step.JobID, s.Turns)
				output, err := cfg.Tool.Execute(ctx, key, s.Pending)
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
