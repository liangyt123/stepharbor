package main

import (
	"context"
	"fmt"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestBenchmarkCoverageResume(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	c := Config{DB: filepath.Join(t.TempDir(), "coverage.db"), ID: "coverage", Benchmark: "coverage", Rounds: 3, Budget: 9, Offline: true}
	first, err := run(ctx, c, "offline", nil, verify(nil, true))
	if err != nil {
		t.Fatal(err)
	}
	state, err := final(first)
	if err != nil || state.Status != "converged" || len(state.Findings) != 6 || len(missingCoverage(&state)) != 0 {
		t.Fatalf("state=%+v err=%v", state, err)
	}
	for _, f := range state.Findings {
		if f.Receipt.Polynomial == nil || f.Receipt.FormalStatus != "unverified" {
			t.Fatalf("receipt=%+v", f.Receipt)
		}
	}
	c.Resume = true
	next, err := run(ctx, c, "offline", nil, verify(nil, true))
	if err != nil || !reflect.DeepEqual(first, next) {
		t.Fatalf("resume mismatch %v", err)
	}
}
func TestExplorationResumeAndPowerCheck(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	c := Config{DB: filepath.Join(t.TempDir(), "explore.db"), ID: "explore", Rounds: 2, Offline: true}
	first, err := explore(ctx, c, "integer powers", nil)
	if err != nil || len(first.Values) != 10 || first.ProofStatus != "unverified" {
		t.Fatalf("%+v %v", first, err)
	}
	c.Resume = true
	next, err := explore(ctx, c, "integer powers", nil)
	if err != nil || !reflect.DeepEqual(first, next) {
		t.Fatalf("resume mismatch %v", err)
	}
	for _, tc := range []struct {
		e     PowerExample
		equal bool
	}{{PowerExample{3, 4, 5, 2}, true}, {PowerExample{3, 4, 5, 3}, false}, {PowerExample{10000, 10000, 10000, 32}, false}} {
		r, err := checkPower(tc.e)
		if err != nil || r.Equal != tc.equal {
			t.Fatalf("%+v %v", r, err)
		}
	}
	if _, err := checkPower(PowerExample{1, 1, 2, 33}); err == nil {
		t.Fatal("unbounded experiment accepted")
	}
}

func TestExplorationFailureIncludesCause(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	c := Config{DB: filepath.Join(t.TempDir(), "failed.db"), ID: "failed", Rounds: 1}
	_, err := explore(ctx, c, "integer powers", func(context.Context, string) (explorationReply, error) {
		return explorationReply{}, fmt.Errorf("unknown field task")
	})
	if err == nil || !strings.Contains(err.Error(), "r01-plan") || !strings.Contains(err.Error(), "unknown field task") {
		t.Fatalf("missing failure cause: %v", err)
	}
}

func TestExplorationReplyValidation(t *testing.T) {
	for _, reply := range []explorationReply{
		{},
		{Text: strings.Repeat("x", 1501)},
		{Text: "plan", Experiments: []PowerExample{{1, 2, 3, 33}}},
	} {
		if err := validateExplorationReply(reply); err == nil {
			t.Fatalf("accepted invalid reply: %+v", reply)
		}
	}
	if err := validateExplorationReply(explorationReply{Text: "plan", Experiments: []PowerExample{{3, 4, 5, 2}}}); err != nil {
		t.Fatal(err)
	}
}

func TestExplorationRoleRouting(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	c := Config{DB: filepath.Join(t.TempDir(), "route.db"), ID: "route", Rounds: 1, Model: "reason", PlanModel: "planner", ReviewModel: "critic"}
	models := map[string]int{}
	var mu sync.Mutex
	report, err := explore(ctx, c, "integer powers", nil, func(_ context.Context, model, _ string) (explorationReply, error) {
		mu.Lock()
		models[model]++
		mu.Unlock()
		return explorationReply{Text: "test"}, nil
	})
	mu.Lock()
	defer mu.Unlock()
	if err != nil || len(report.Values) != 5 || models["planner"] != 1 || models["reason"] != 3 || models["critic"] != 1 {
		t.Fatalf("models=%v err=%v", models, err)
	}
}
