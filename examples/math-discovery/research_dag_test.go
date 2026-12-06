package main

import (
	"context"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"stepharbor/src/dag"
)

func TestResearchDAGCoverageAndResume(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	db := filepath.Join(t.TempDir(), "research-dag.db")
	run := func(resume bool) (State, error) {
		return executeResearchDAG(ctx, db, "coverage", resume, 10, 16, "fixture", "", true, true, nil, goalPolicy{enabled: true})
	}
	s, err := run(false)
	if err != nil {
		t.Fatal(err)
	}
	if s.SearchStatus != "converged" || s.Round != 6 || s.Issued != 6 || len(s.GraphNodes) != 18 || len(missingGoals(s)) != 0 {
		t.Fatalf("unexpected research state: %+v", s)
	}
	if !reflect.DeepEqual(s.GraphNodes[2].DependsOn, []string{"r01-plan", "r01-b01"}) ||
		!reflect.DeepEqual(s.GraphNodes[3].DependsOn, []string{"r01-join"}) ||
		!reflect.DeepEqual(s.GraphNodes[5].DependsOn, []string{"r02-plan", "r01-join", "r02-b01"}) {
		t.Fatalf("unexpected DAG dependencies: %+v", s.GraphNodes)
	}
	for _, n := range s.GraphNodes {
		if n.Status != dag.Succeeded {
			t.Fatalf("node did not succeed: %+v", n)
		}
	}
	restored, err := run(true)
	if err != nil || !reflect.DeepEqual(s, restored) {
		t.Fatalf("resume=%+v err=%v", restored, err)
	}
}

func TestResearchDAGFanoutBudget(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	s, err := executeResearchDAG(ctx, filepath.Join(t.TempDir(), "research.db"), "budget", false, 3, 3, "fixture", "", true, true, nil, goalPolicy{})
	if err != nil {
		t.Fatal(err)
	}
	if s.Issued != 3 || s.Round != 2 || s.SearchStatus != "candidate_limit" || len(s.GraphNodes) != 7 {
		t.Fatalf("unexpected budget: %+v", s)
	}
	if !reflect.DeepEqual(s.GraphNodes[3].DependsOn, []string{"r01-plan", "r01-b01", "r01-b02"}) {
		t.Fatalf("join did not receive both candidate parents: %+v", s.GraphNodes)
	}
}
