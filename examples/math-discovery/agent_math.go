package main

import (
	"context"
	"fmt"

	"github.com/liangyt123/stepharbor/plugins/harness"
	"github.com/liangyt123/stepharbor/plugins/sage"
)

func runMathAgent(ctx context.Context, c Config, topic, endpoint, token string, turns int) (harness.AgentResult, error) {
	if !validText(topic, 1000) || turns < 1 || turns > 8 || c.Offline {
		return harness.AgentResult{}, fmt.Errorf("agent requires a public topic, online model and 1..8 turns")
	}
	return harness.RunService(ctx, harness.ServiceConfig{
		Name: "math-agent", Version: digest(fmt.Sprintf("%q/%q/%q/%q", c.Provider, c.Model, c.Endpoint, c.ChatTokenField)), Endpoint: endpoint, Token: token, Capability: "math-research", App: c.graphConfig(),
		Prompt: "You are a bounded mathematical research agent. Use native Mathlib propositions when advertised. Never generate shell commands. Finite computation and native unverified replay are not certified proof. Report failures and unknowns; do not claim novelty. Use compute only if math-compute is registered. Bounded Sage operations: " + sage.Catalog(),
		Generate: func(ctx context.Context, prompt string, validate ...func(harness.Action) error) (harness.Action, error) {
			return modelJSON[harness.Action](c.parallelContext(ctx), c, prompt, validate...)
		},
	}, c.ID, topic, turns, c.Resume)
}
