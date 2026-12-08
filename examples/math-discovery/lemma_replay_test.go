package main

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/liangyt123/stepharbor"
	"github.com/liangyt123/stepharbor/plugins/lean"
	"github.com/liangyt123/stepharbor/src/dag"
	"github.com/liangyt123/stepharbor/src/service"
	"github.com/liangyt123/stepharbor/src/service/wire"
)

const recursiveStatement = "(1 = 1) ∧ ((2 = 2) ∧ (3 = 3))"

func TestRecursiveLemmaReplay(t *testing.T) {
	t.Run("mock", func(t *testing.T) {
		check := func(_ context.Context, c Candidate) (Receipt, error) {
			src, err := source(c)
			if err != nil {
				return Receipt{}, err
			}
			if c.Path == "combine" && !strings.Contains(src, "exact And.intro") {
				t.Fatal("expected exact conjunction composition")
			}
			return Receipt{Status: "proved", Source: src, SourceSHA256: digest(src)}, nil
		}
		exerciseLemmaReplay(t, check)
	})
	t.Run("real-Lean", func(t *testing.T) {
		path := os.Getenv("STEPHARBOR_LEAN_PROJECT")
		if path == "" {
			t.Skip("requires prepared Mathlib project")
		}
		project, err := lean.OpenProject(path)
		if err != nil {
			t.Fatal(err)
		}
		exerciseLemmaReplay(t, verify(project, false))
	})
}

func exerciseLemmaReplay(t *testing.T, check verifier) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	c := Config{DB: filepath.Join(t.TempDir(), "math.db"), Statement: recursiveStatement, Workers: 2}
	if err := c.prepareParallel(); err != nil {
		t.Fatal(err)
	}
	app, err := stepharbor.Open(ctx, c.graphConfig())
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	reg, err := registerMath(app, mathTools{config: c, check: check, maxNodes: 8}, "recursive-fixture")
	if err != nil {
		t.Fatal(err)
	}
	if err := app.Start(ctx); err != nil {
		t.Fatal(err)
	}
	token := strings.Repeat("x", 32)
	handler, err := service.Handler(reg, token)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(handler)
	defer server.Close()
	client, err := wire.NewClient(server.URL, token)
	if err != nil {
		t.Fatal(err)
	}
	call := func(req service.Request) service.Response {
		t.Helper()
		r, err := client.Call(ctx, req)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	node := func(id, goal, path string, parents ...string) service.Node {
		raw, _ := json.Marshal(MathJob{Operation: "prove", Proof: &MathProofInput{Goal: goal, Path: path}})
		return service.Node{ID: id, Input: raw, DependsOn: parents}
	}
	req := service.Request{Operation: "submit", Capability: "math-research", RunID: "recursive", Nodes: []service.Node{
		node("a", "gl", "rfl"), node("b", "grl", "rfl"), node("c", "grr", "rfl"),
		node("d", "gr", "combine", "b", "c"), node("e", "g", "combine", "a", "d"),
	}}
	if r := call(req); r.Error != nil {
		t.Fatalf("%+v", r)
	}
	for {
		r := call(service.Request{Operation: "result", Capability: "math-research", RunID: "recursive"})
		if r.Error == nil {
			raw, _ := json.Marshal(r.Data)
			var result struct{ Values map[string]MathResult }
			if err := json.Unmarshal(raw, &result); err != nil {
				t.Fatal(err)
			}
			final := result.Values["e"]
			if len(result.Values) != 5 || final.ProofStatus != "proved" || final.ProofDepth != 3 || final.Statement != recursiveStatement || final.Proof == nil || !strings.Contains(final.Proof.Source, "namespace research_dep_2") {
				t.Fatalf("%s", raw)
			}
			break
		}
		if r.Error.Code != "not_ready" {
			t.Fatalf("%+v", r)
		}
		select {
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-time.After(20 * time.Millisecond):
		}
	}
}
func TestLemmaReplayRejectsInvalidEvidence(t *testing.T) {
	c := Candidate{Statement: "True ∧ True", Path: "combine"}
	src, err := source(Candidate{Statement: "True", Path: "decide"})
	if err != nil {
		t.Fatal(err)
	}
	good := MathResult{ProofStatus: "proved", Statement: "True", ProofDepth: 1, Proof: &Receipt{Status: "proved", Source: src, SourceSHA256: digest(src)}}
	for _, parent := range []MathResult{{}, {ProofStatus: "unknown", Proof: good.Proof, Statement: "True", ProofDepth: 1}, {ProofStatus: "proved", Proof: good.Proof, Statement: "False", ProofDepth: 1}, {ProofStatus: "proved", Proof: good.Proof, Statement: "True", ProofDepth: 4}} {
		candidate := c
		if _, err := replayParents(&candidate, []dag.Parent[MathResult]{{Value: parent}}); err == nil {
			t.Fatalf("accepted %+v", parent)
		}
	}
	if _, err := replayParents(&c, []dag.Parent[MathResult]{{Value: good}, {Value: good}}); err == nil {
		t.Fatal("duplicate lemma accepted")
	}
	ttools := mathTools{config: Config{Statement: recursiveStatement}, check: func(context.Context, Candidate) (Receipt, error) {
		t.Fatal("verification should not run")
		return Receipt{}, nil
	}}
	if ttools.standalone(MathProofInput{Path: "combine"}, "prove") == nil {
		t.Fatal("standalone combine accepted")
	}
	if _, err := ttools.candidate(MathProofInput{Goal: "invented", Path: "rfl"}, false); err == nil {
		t.Fatal("unreviewed goal accepted")
	}
	if _, err := ttools.candidate(MathProofInput{Goal: "g", Equality: &Equality{Domain: "Nat", Left: "x", Right: "x"}, Path: "rfl"}, false); err == nil {
		t.Fatal("ambiguous target accepted")
	}
}
