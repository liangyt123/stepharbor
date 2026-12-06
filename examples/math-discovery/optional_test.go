package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"

	"stepharbor/plugins/lean"
	policy "stepharbor/plugins/search"
)

func TestVectorMemorySnapshotAndPublication(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	old, _ := vectorEvidence(Polynomial{[]int64{9}, []int64{9}})
	bad := old
	bad.Equal = false
	var searches, puts int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/api/embed":
			var input struct {
				Input []string
				Model string
			}
			if err := json.NewDecoder(r.Body).Decode(&input); err != nil || input.Model != vectorModel {
				t.Errorf("embedding input %v %v", input, err)
			}
			vectors := make([][]float32, len(input.Input))
			for i := range vectors {
				vectors[i] = make([]float32, 768)
				vectors[i][0] = 1
			}
			json.NewEncoder(w).Encode(map[string]any{"embeddings": vectors})
		case strings.HasSuffix(r.URL.Path, "/points/search"):
			searches++
			json.NewEncoder(w).Encode(map[string]any{"result": []any{map[string]any{"payload": old}, map[string]any{"payload": bad}, map[string]any{"payload": old}}})
		case strings.HasSuffix(r.URL.Path, "/points"):
			if r.Method != "PUT" || r.URL.Query().Get("wait") != "true" {
				t.Errorf("bad upsert: %s %s", r.Method, r.URL)
			}
			puts++
			w.Write([]byte(`{}`))
		default:
			w.Write([]byte(`{}`))
		}
	}))
	defer server.Close()
	c := Config{DB: filepath.Join(t.TempDir(), "vector.db"), ID: "test", Rounds: 1, Budget: 1, Benchmark: "coverage", Endpoint: server.URL + "/api/generate", VectorURL: server.URL}
	ask := func(_ context.Context, prompt string) (modelReply, error) {
		if !strings.Contains(prompt, "Previously checked example") {
			t.Fatal("memory not supplied")
		}
		return modelReply{Polynomials: []Polynomial{{[]int64{1, 2}, []int64{1, 2}}}}, nil
	}
	first, err := run(ctx, c, "exact-polynomial", ask, verify(nil, false))
	if err != nil {
		t.Fatal(err)
	}
	state, err := final(first)
	if err != nil || len(state.SharedEvidence) != 1 || len(state.Findings) != 1 || len(missingCoverage(&state)) != 5 {
		t.Fatalf("state=%+v err=%v", state, err)
	}
	rows, err := vectorMemory(ctx, c, state.Findings, true)
	if err != nil || len(rows) != 1 || puts != 1 {
		t.Fatalf("publish %v %v puts=%d", rows, err, puts)
	}
	c.Resume = true
	next, err := run(ctx, c, "exact-polynomial", func(context.Context, string) (modelReply, error) {
		t.Fatal("resume inferred again")
		return modelReply{}, nil
	}, verify(nil, false))
	if err != nil || !reflect.DeepEqual(first, next) || searches != 1 {
		t.Fatalf("resume mismatch %v searches=%d", err, searches)
	}
}

func TestCopilotReceiptAndFallback(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell fixture")
	}
	for _, success := range []bool{true, false} {
		dir := t.TempDir()
		lake := filepath.Join(dir, "lake")
		output := "exit 1"
		if success {
			output = `echo "'research_goal' depends on axioms: [propext]"; exit 0`
		}
		script := fmt.Sprintf("#!/bin/sh\nfor last; do :; done\nif grep -q 'search_proof' \"$last\"; then\n%s\nfi\necho \"'research_goal' depends on axioms: [propext]\"\n", output)
		if err := os.WriteFile(lake, []byte(script), 0700); err != nil {
			t.Fatal(err)
		}
		project := &lean.Project{Dir: dir, Lake: lake}
		p := Polynomial{[]int64{1}, []int64{1}}
		candidate := Candidate{Polynomial: &p}
		r, err := checked(context.Background(), candidate, func(ctx context.Context, c Candidate) (Receipt, error) {
			return verifyPolynomial(ctx, *c.Polynomial, project, false, true)
		}, false)
		if err != nil || r.FormalStatus != "proved" || r.Search == nil || (r.Search.Status == "proved") != success || (r.Source == r.Search.Source) != success {
			t.Fatalf("success=%v r=%+v err=%v", success, r, err)
		}
	}
}

func TestProofPruningAccounting(t *testing.T) {
	leaf := &goal{ID: "g", Statement: "True"}
	makeFinding := func(path, id, parent string) Finding {
		return Finding{Candidate: Candidate{Statement: "True", Target: "g", Path: path, Parent: parent}, Receipt: Receipt{Status: "unproved", NodeID: id, Display: "same", GoalCount: 1}}
	}
	s := &State{Findings: []Finding{makeFinding("intro", "a", ""), makeFinding("intro/intro", "b", "a"), makeFinding("intro/intro/intro", "c", "b"), makeFinding("simp", "d", ""), makeFinding("ring", "e", ""), makeFinding("omega", "f", "")}}
	seen := policy.Keys[string]{}
	for _, action := range actions {
		a, b, ok := proofKeys(Candidate{Target: "g", Path: "simp/" + action})
		if ok {
			seen[a], seen[b] = true, true
		}
	}
	paths := proofFrontier(s, leaf, seen)
	p := s.Pruning
	if len(paths) == 0 || p.ExhaustedParents != 1 || p.DuplicatePaths == 0 || p.RepeatedDisplays == 0 || p.StagnantDisplays == 0 || p.CycleDisplays == 0 || p.EligibleParents != p.ExhaustedParents+p.SelectedParents+p.DeferredParents || p.BeamWidthPeak > 6 {
		t.Fatalf("pruning %+v", p)
	}
	candidates, err := generate(Config{Statement: "True", Offline: true}, nil)(context.Background(), s, 2)
	if err != nil || len(candidates) != 2 || s.Pruning.PlanningCalls != 1 || s.Pruning.SelectedOptions != 2 || s.Pruning.OfferedOptions < 2 {
		t.Fatalf("planning %+v %v", s.Pruning, err)
	}
}
