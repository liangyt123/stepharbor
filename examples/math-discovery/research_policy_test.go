package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"
)

func TestGoalCoverageAndResume(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	db := filepath.Join(t.TempDir(), "goals.db")
	run := func(resume bool) (State, error) {
		return executeAdaptiveConfigured(ctx, db, "goals", resume, 10, 16, "fixture", "", true, true, nil, goalPolicy{enabled: true})
	}
	s, err := run(false)
	if err != nil || s.SearchStatus != "converged" || s.Round != 6 || s.Issued != 6 || len(s.ResearchPlans) != 6 || len(missingGoals(s)) != 0 {
		t.Fatalf("coverage=%+v err=%v", s, err)
	}
	r, err := run(true)
	if err != nil || r.Issued != s.Issued || len(r.ResearchPlans) != 6 {
		t.Fatalf("resume=%+v err=%v", r, err)
	}
}

func TestGoalEvidenceRequiresExactVerdict(t *testing.T) {
	c := Candidate{[]int64{1}, []int64{2}}
	e := recordEvidence(1, candidateKey(c), c, false)
	if evidenceGoal(e) != "constant-counterexample" {
		t.Fatal("incorrect coverage")
	}
	e.Status = "accepted"
	if evidenceGoal(e) != "" {
		t.Fatal("incorrect verdict credited")
	}
}

func TestJevPlanValidatesChoicesAndBounds(t *testing.T) {
	for _, tc := range []struct {
		goal, width string
		probability float64
		valid       bool
	}{
		{"linear-identity", "2", 0.8, true},
		{"unknown", "2", 0.8, false},
		{"linear-identity", "9", 0.8, false},
		{"linear-identity", "2", 0.2, false},
	} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			answer := func(value string) map[string]any {
				return map[string]any{"type": "choice", "choice": value, "probabilities": map[string]float64{value: tc.probability}}
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"model": "fixture", "answers": map[string]any{"goal": answer(tc.goal), "width": answer(tc.width)},
			})
		}))
		plan, err := jevPlan(context.Background(), server.URL, []string{"linear-identity"}, 2)
		server.Close()
		if (err == nil) != tc.valid || (tc.valid && (plan.Goal != tc.goal || plan.Width != 2 || plan.Source != "jevany:fixture")) {
			t.Fatalf("case=%+v plan=%+v err=%v", tc, plan, err)
		}
	}
}
