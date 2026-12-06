package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestParseLeanPremises(t *testing.T) {
	output := "Proof.lean:5:2: info: Nat.add_zero : ∀ n : Nat, n + 0 = n\n" +
		"Nat.zero_add : ∀ n : Nat, 0 + n = n\n" +
		"Nat.add_zero : duplicate\nProof.lean:6:2: error: unsolved goals\nx : Nat\n⊢ x + 0 = x\n"
	if got := parseLeanPremises(output); !reflect.DeepEqual(got, []string{"Nat.add_zero", "Nat.zero_add"}) {
		t.Fatalf("premises=%v", got)
	}
	if tactic := premiseTactic("apply:Nat.add_zero"); tactic != "apply _root_.«Nat».«add_zero»" {
		t.Fatalf("tactic=%q", tactic)
	}
	for _, action := range []string{"apply:Nat.add_zero; sorry", "apply:Nat..add_zero", "apply:Nat.add_zero x", "exact:foo\n#check"} {
		if premiseTactic(action) != "" {
			t.Fatalf("invalid premise accepted: %q", action)
		}
	}
}

func TestPremiseSelectionDAG(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct{ Prompt string }
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		path := "intro"
		if strings.Contains(req.Prompt, "intro/apply:Nat.add_zero") {
			path = "intro/apply:Nat.add_zero"
		}
		payload, _ := json.Marshal(map[string]any{"Recipes": []string{path}})
		_ = json.NewEncoder(w).Encode(map[string]any{"response": string(payload)})
	}))
	defer server.Close()
	t.Setenv("MATH_DISCOVERY_OLLAMA_URL", server.URL)
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	db := filepath.Join(t.TempDir(), "premises.db")
	check := func(_ context.Context, source, recipe string) FormalProof {
		p := FormalProof{Source: source, SourceSHA256: sourceDigest(source), Backend: "test-only", Status: "error"}
		if recipe == "intro" {
			p.RemainingGoals = []string{"n + 0 = n"}
			p.Premises = []string{"Nat.add_zero"}
		}
		if recipe == "intro/apply:Nat.add_zero" {
			p.Status = "proved"
		}
		return p
	}
	run := func(resume bool) (TheoremReport, error) {
		return executeTheoremWithChecker(ctx, db, "premise", "fixture", "∀ n : ℕ, n + 0 = n", 2, 4, false, resume, "mock-premise-checker", check)
	}
	report, err := run(false)
	if err != nil {
		t.Fatal(err)
	}
	if report.ProofStatus != "proved" || len(report.Attempts) != 2 || report.Attempts[1].Recipe != "intro/apply:Nat.add_zero" || report.Attempts[1].ContinuationOf != report.Attempts[0].NodeID {
		t.Fatalf("unexpected result: %+v", report)
	}
	if !strings.Contains(report.Attempts[1].Proof.Source, "apply _root_.«Nat».«add_zero»") {
		t.Fatal("retrieved premise not rendered")
	}
	restored, err := run(true)
	if err != nil || !reflect.DeepEqual(report, restored) {
		t.Fatalf("premise resume mismatch: %v", err)
	}
	if allowsPremise(report.Attempts[0], "apply:Nat.zero_add") {
		t.Fatal("unretrieved premise accepted")
	}
}

func TestBoundedLeanOutput(t *testing.T) {
	var output boundedLeanOutput
	p := []byte(strings.Repeat("x", 128<<10))
	if n, err := output.Write(p); err != nil || n != len(p) || output.buffer.Len() != 64<<10 {
		t.Fatalf("bounded write: n=%d err=%v len=%d", n, err, output.buffer.Len())
	}
	if n, err := output.Write(p); err != nil || n != len(p) || output.buffer.Len() != 64<<10 {
		t.Fatalf("second bounded write: n=%d err=%v len=%d", n, err, output.buffer.Len())
	}
}
