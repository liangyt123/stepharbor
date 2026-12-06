package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"time"
)

// ResearchPlan is an auditable, bounded decision, not a theorem or proof.
// Probability describes model preference, not mathematical truth.
type ResearchPlan struct {
	Goal        string
	Width       int
	Source      string
	Probability float64
}

type goalPolicy struct {
	enabled bool
	jev     bool
}

var coverageGoals = []string{
	"constant-identity", "constant-counterexample",
	"linear-identity", "linear-counterexample",
	"higher-identity", "higher-counterexample",
}

func goalDescription(goal string) string {
	switch goal {
	case "constant-identity":
		return "equal constant polynomials (degree 0)"
	case "constant-counterexample":
		return "unequal constant polynomials (degree 0)"
	case "linear-identity":
		return "equal polynomials with maximum normalized degree 1"
	case "linear-counterexample":
		return "unequal polynomials with maximum normalized degree 1"
	case "higher-identity":
		return "equal polynomials with maximum normalized degree 2 to 8"
	case "higher-counterexample":
		return "unequal polynomials with maximum normalized degree 2 to 8"
	}
	return ""
}

func normalizedDegree(a []int64) int {
	for i := len(a) - 1; i > 0; i-- {
		if a[i] != 0 {
			return i
		}
	}
	return 0
}

func evidenceGoal(e EvidenceRecord) string {
	checked, ok := checkedMemoryEvidence(e)
	if !ok {
		return ""
	}
	c := checked.Candidate
	prefix := "constant"
	switch d := max(normalizedDegree(c.Left), normalizedDegree(c.Right)); {
	case d == 1:
		prefix = "linear"
	case d > 1:
		prefix = "higher"
	}
	if checked.Status == "accepted" {
		return prefix + "-identity"
	}
	return prefix + "-counterexample"
}

// Only new evidence in this run contributes to coverage. Prior RAG results
// are not credited as newly completed goals.
func missingGoals(s State) []string {
	covered := map[string]bool{}
	for _, e := range s.Evidence {
		covered[evidenceGoal(e)] = true
	}
	var missing []string
	for _, goal := range coverageGoals {
		if !covered[goal] {
			missing = append(missing, goal)
		}
	}
	return missing
}

func (p goalPolicy) choose(ctx context.Context, s State, limit int) (ResearchPlan, error) {
	missing := missingGoals(s)
	if limit <= 0 || len(missing) == 0 {
		return ResearchPlan{}, nil
	}
	fallback := ResearchPlan{Goal: missing[0], Width: min(limit, 2), Source: "coverage-rules"}
	if !p.jev {
		return fallback, nil
	}
	plan, err := jevPlan(ctx, serviceURL("MATH_DISCOVERY_JEV_URL", "http://127.0.0.1:8008")+"/v1/systemone", missing, limit)
	if ctx.Err() != nil {
		return ResearchPlan{}, ctx.Err()
	}
	if err != nil {
		fallback.Source = "coverage-rules-fallback"
		return fallback, nil
	}
	return plan, nil
}

func jevPlan(ctx context.Context, endpoint string, missing []string, limit int) (ResearchPlan, error) {
	if len(missing) == 0 || limit < 1 || limit > 8 {
		return ResearchPlan{}, fmt.Errorf("invalid decision bounds")
	}
	goals := make(map[string]string, len(missing))
	for _, goal := range missing {
		goals[goal] = goalDescription(goal)
	}
	widths := map[string]string{}
	for i := 1; i <= limit; i++ {
		widths[strconv.Itoa(i)] = fmt.Sprintf("Evaluate up to %d candidate comparisons", i)
	}
	body := map[string]any{
		"model": "jevany-latest",
		"state": map[string]any{"remaining_goals": missing, "round_candidate_limit": limit, "task": "bounded integer polynomial coverage benchmark"},
		"questions": map[string]any{
			"goal":  map[string]any{"type": "choice", "instructions": "Choose one uncovered benchmark goal.", "criteria": goals},
			"width": map[string]any{"type": "choice", "instructions": "Choose an economical number of experiments for the next round.", "criteria": widths},
		},
	}
	raw, err := json.Marshal(body)
	if err != nil {
		return ResearchPlan{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(raw))
	if err != nil {
		return ResearchPlan{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	client := &http.Client{Timeout: 30 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Do(req)
	if err != nil {
		return ResearchPlan{}, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return ResearchPlan{}, fmt.Errorf("JevAny status %d", res.StatusCode)
	}
	type choice struct {
		Type          string
		Choice        string
		Probabilities map[string]float64
	}
	var result struct {
		Model   string
		Answers map[string]choice
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 64<<10)).Decode(&result); err != nil {
		return ResearchPlan{}, err
	}
	goal, width := result.Answers["goal"], result.Answers["width"]
	n, err := strconv.Atoi(width.Choice)
	if err != nil || goal.Type != "choice" || width.Type != "choice" || goals[goal.Choice] == "" || widths[width.Choice] == "" || n < 1 || n > limit {
		return ResearchPlan{}, fmt.Errorf("decision outside allowed choices")
	}
	gp, gok := goal.Probabilities[goal.Choice]
	wp, wok := width.Probabilities[width.Choice]
	if !gok || !wok || gp < 0.5 || gp > 1 || wp < 0.5 || wp > 1 {
		return ResearchPlan{}, fmt.Errorf("decision confidence below threshold or invalid")
	}
	return ResearchPlan{Goal: goal.Choice, Width: n, Source: "jevany:" + result.Model, Probability: min(gp, wp)}, nil
}

// The offline fixtures are deterministic and exercise the coverage logic;
// they are not evidence of model performance.
func goalFixture(goal string, round int) []Candidate {
	n := int64(round + 1)
	a := []int64{n}
	switch goal {
	case "linear-identity", "linear-counterexample":
		a = append(a, 1)
	case "higher-identity", "higher-counterexample":
		a = append(a, 0, 1)
	}
	b := append([]int64(nil), a...)
	switch goal {
	case "constant-counterexample", "linear-counterexample", "higher-counterexample":
		b[0]++
	default:
		b = append(b, 0)
	}
	return []Candidate{{Left: a, Right: b}}
}
