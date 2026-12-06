package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestDecisionModelOrderingAndFallback(t *testing.T) {
	for _, tc := range []struct {
		name, response, source string
		first                  int
	}{
		{"valid", "{\"Order\":[1,0]}", "ollama:fixture", 1},
		{"duplicate", "{\"Order\":[1,1]}", "rules-fallback", 0},
		{"incomplete", "{\"Order\":[1]}", "rules-fallback", 0},
		{"out of range", "{\"Order\":[2,0]}", "rules-fallback", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_ = json.NewEncoder(w).Encode(map[string]string{"response": tc.response})
			}))
			defer server.Close()
			state := State{Candidates: []Candidate{
				{[]int64{1}, []int64{1}},
				{[]int64{2}, []int64{3}},
			}}
			s, err := decideWithModel(context.Background(), state, "fixture", false, server.URL)
			if err != nil || len(s.DecisionSources) != 1 || s.DecisionSources[0] != tc.source || evaluationOrder(s)[0] != tc.first {
				t.Fatalf("decision=%+v err=%v", s, err)
			}
			s, err = evaluate(context.Background(), s)
			if err != nil || s.Accepted != 1 || s.Rejected != 1 || len(s.Evidence) != 2 {
				t.Fatalf("verification=%+v err=%v", s, err)
			}
			if tc.first == 1 && s.Evidence[0].Status != "rejected" {
				t.Fatal("model ranking did not affect evaluation order")
			}
		})
	}
}

func TestDecisionOfflineUsesRules(t *testing.T) {
	s, err := decideWithModel(context.Background(), State{}, "unused", true, "invalid-url")
	if err != nil || len(s.DecisionSources) != 1 || s.DecisionSources[0] != "rules" {
		t.Fatalf("offline decision=%+v err=%v", s, err)
	}
}

func TestEvaluationOrderRejectsInvalidPermutation(t *testing.T) {
	s := State{Candidates: make([]Candidate, 2), Decisions: []Decision{{Index: 1}, {Index: 1}}}
	order := evaluationOrder(s)
	if order[0] != 0 || order[1] != 1 {
		t.Fatalf("unexpected fallback: %v", order)
	}
}
