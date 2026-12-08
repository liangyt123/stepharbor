package main

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"time"

	policy "github.com/liangyt123/stepharbor/plugins/search"
	"github.com/liangyt123/stepharbor/src/httpkit"
)

// A decision is a bounded scheduling preference, not mathematical evidence.
type BenchmarkDecision struct {
	Round, Width          int
	Goal, Source, Ranking string
	Probability           float64
}

func orderPolynomials(ctx context.Context, ask proposer, candidates []Candidate) ([]Candidate, error) {
	if len(candidates) == 0 || len(candidates) > 8 {
		return nil, fmt.Errorf("invalid ranking width")
	}
	values := make([]Polynomial, len(candidates))
	for i, c := range candidates {
		if c.Polynomial == nil {
			return nil, fmt.Errorf("missing polynomial")
		}
		values[i] = *c.Polynomial
	}
	raw, err := json.Marshal(values)
	if err != nil {
		return nil, err
	}
	reply, err := ask(ctx, fmt.Sprintf("Rank these public integer polynomial examples for varied coefficient patterns. Return JSON {Order:[...]} containing a complete permutation of indices 0..%d; no mathematical verdict. Examples: %s", len(values)-1, raw))
	if err != nil {
		return nil, err
	}
	if len(reply.Order) != len(values) {
		return nil, fmt.Errorf("incomplete ranking")
	}
	seen := policy.Keys[int]{}
	out := make([]Candidate, 0, len(values))
	for _, i := range reply.Order {
		if i < 0 || i >= len(values) || !seen.Admit(i) {
			return nil, fmt.Errorf("invalid ranking permutation")
		}
		out = append(out, candidates[i])
	}
	return out, nil
}

func chooseCoverage(ctx context.Context, endpoint string, goals []string, limit int) (string, int, float64, error) {
	return chooseResearch(ctx, endpoint, goals, limit, "bounded public polynomial comparison benchmark", "")
}

// Both benchmark and topic research share the bounded decision protocol.
func chooseResearch(ctx context.Context, endpoint string, goals []string, limit int, task, outcomes string) (string, int, float64, error) {
	if len(goals) == 0 || limit < 1 || limit > 8 {
		return "", 0, 0, fmt.Errorf("invalid coverage bounds")
	}
	choices := map[string]string{}
	for _, g := range goals {
		choices[g] = g
	}
	widths := map[string]string{}
	for i := 1; i <= limit; i++ {
		widths[strconv.Itoa(i)] = fmt.Sprintf("Verify up to %d candidates", i)
	}
	body := map[string]any{"model": "jevany-latest", "state": map[string]any{"remaining_goals": goals, "round_candidate_limit": limit, "task": task, "prior_outcomes": outcomes}, "questions": map[string]any{"goal": map[string]any{"type": "choice", "instructions": "Choose one available research direction", "criteria": choices}, "width": map[string]any{"type": "choice", "instructions": "Choose an economical width", "criteria": widths}}}
	client, err := httpkit.NewJSONClient(httpkit.JSONConfig{BaseURL: endpoint, Timeout: 30 * time.Second, MaxResponseBytes: 64 << 10, Client: &http.Client{Timeout: 30 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}})
	if err != nil {
		return "", 0, 0, err
	}
	defer client.Close()
	type choice struct {
		Type, Choice  string
		Probabilities map[string]float64
	}
	var result struct{ Answers map[string]choice }
	if _, err = resourceCall(ctx, "jev", func() (struct{}, error) { return struct{}{}, client.CallJSON(ctx, "/v1/systemone", body, &result) }); err != nil {
		return "", 0, 0, err
	}
	g, w := result.Answers["goal"], result.Answers["width"]
	width, err := strconv.Atoi(w.Choice)
	p, q := g.Probabilities[g.Choice], w.Probabilities[w.Choice]
	if err != nil || g.Type != "choice" || w.Type != "choice" || choices[g.Choice] == "" || widths[w.Choice] == "" || width < 1 || width > limit || math.IsNaN(p) || math.IsNaN(q) || p < 0.5 || p > 1 || q < 0.5 || q > 1 {
		return "", 0, 0, fmt.Errorf("invalid coverage decision")
	}
	return g.Choice, width, min(p, q), nil
}
