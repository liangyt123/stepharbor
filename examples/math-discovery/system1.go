package main

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"stepharbor/plugins/llm/ollama"
)

// evaluationOrder accepts only a complete permutation, including for restored state.
func evaluationOrder(s State) []int {
	n := len(s.Candidates)
	order := make([]int, n)
	for i := range order {
		order[i] = i
	}
	if len(s.Decisions) != n {
		return order
	}
	seen := make([]bool, n)
	for _, d := range s.Decisions {
		if d.Index < 0 || d.Index >= n || seen[d.Index] {
			return order
		}
		seen[d.Index] = true
	}
	for i, d := range s.Decisions {
		order[i] = d.Index
	}
	return order
}

// decideWithModel always retains the deterministic policy as a fallback.
// Ranking affects ordering, not the verdict or the number of candidates verified.
func decideWithModel(ctx context.Context, s State, model string, offline bool, endpoint string) (State, error) {
	s, err := decide(ctx, s)
	if err != nil {
		return s, err
	}
	source := "rules"
	if !offline && model != "" {
		order, err := rankCandidates(ctx, endpoint, model, s.Candidates)
		if ctx.Err() != nil {
			return s, ctx.Err()
		}
		if err != nil {
			source = "rules-fallback"
		} else {
			s.Decisions = make([]Decision, len(order))
			for i, index := range order {
				s.Decisions[i] = Decision{Index: index, Priority: len(order) - i}
			}
			s.DecisionHistory[len(s.DecisionHistory)-1] = append([]Decision(nil), s.Decisions...)
			source = "ollama:" + model
		}
	}
	s.DecisionSources = append(s.DecisionSources, source)
	return s, nil
}

func rankCandidates(ctx context.Context, endpoint, model string, candidates []Candidate) ([]int, error) {
	if len(candidates) == 0 || len(candidates) > 8 {
		return nil, fmt.Errorf("invalid candidate count")
	}
	// Do not send malformed or oversized model output to the ranking model.
	for _, c := range candidates {
		if _, valid := verify(c); !valid {
			return nil, fmt.Errorf("invalid candidate")
		}
	}
	data, err := json.Marshal(candidates)
	if err != nil {
		return nil, err
	}
	payload := map[string]any{
		"model":      model,
		"stream":     false,
		"format":     "json",
		"keep_alive": 0,
		"options":    map[string]any{"num_ctx": 2048, "num_predict": 128, "temperature": 0},
		"prompt":     fmt.Sprintf("Order these integer polynomial comparison examples for presentation, placing varied coefficient patterns first. Return only a JSON object with Order, a permutation of the zero-based indices 0 through %d. Do not decide mathematical truth. Examples: %s", len(candidates)-1, data),
	}
	requestTimeout := 30 * time.Second
	applyThinkingOptions(payload, model, false)
	if isQwen35(model) || isMiniCPM5(model) {
		requestTimeout = 60 * time.Second
	}
	output, err := ollama.GenerateJSON[struct{ Order []int }](ctx, ollama.Config{Endpoint: endpoint, Timeout: requestTimeout, MaxResponseBytes: 64 << 10}, payload)
	if err != nil {
		return nil, err
	}
	if len(output.Order) != len(candidates) {
		return nil, fmt.Errorf("incomplete decision order")
	}
	seen := make([]bool, len(candidates))
	for _, i := range output.Order {
		if i < 0 || i >= len(seen) || seen[i] {
			return nil, fmt.Errorf("invalid decision order")
		}
		seen[i] = true
	}
	return output.Order, nil
}
