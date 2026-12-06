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

func fixtureAuxiliary() AuxiliaryProposal {
	return AuxiliaryProposal{Domain: "Int", Left: "pow(x+1,2)", Right: "x*x+2*x+1", Recipe: "intro_ring", Use: "exact_search"}
}

func TestAuxiliarySourceBoundary(t *testing.T) {
	p := fixtureAuxiliary()
	source, err := auxiliaryProofSource(p)
	if err != nil || !strings.Contains(source, "∀ x : Int") || !strings.Contains(source, "^ 2") {
		t.Fatalf("source=%s err=%v", source, err)
	}
	for _, bad := range []string{"x; sorry", "pow(x,99)", "x/y", "foo(x)", "x + 1001", "x\n", "x//y"} {
		invalid := p
		invalid.Left = bad
		if _, err := auxiliaryProofSource(invalid); err == nil {
			t.Fatalf("unsafe expression accepted: %q", bad)
		}
	}
	receipt := AuxiliaryReceipt{Proposal: p, NodeID: "lemma", Proof: FormalProof{Status: "proved", Source: source, SourceSHA256: sourceDigest(source)}}
	result, err := auxiliaryGoalSource("∀ n : ℤ, n = n", receipt)
	if err != nil || !strings.Contains(result, "theorem research_aux") || !strings.Contains(result, "theorem research_goal : (∀ n : ℤ, n = n)") {
		t.Fatalf("source=%s err=%v", result, err)
	}
	receipt.Proof.Status = "error"
	if _, err := auxiliaryGoalSource("True", receipt); err == nil {
		t.Fatal("failed auxiliary accepted")
	}
	receipt.Proof.Status = "proved"
	receipt.Proof.Source += " "
	if _, err := auxiliaryGoalSource("True", receipt); err == nil {
		t.Fatal("altered auxiliary accepted")
	}
}

func TestAuxiliaryDAG(t *testing.T) {
	for _, succeeds := range []bool{true, false} {
		t.Run(map[bool]string{true: "verified", false: "rejected"}[succeeds], func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var request struct{ Prompt string }
				_ = json.NewDecoder(r.Body).Decode(&request)
				var payload any = map[string]any{"Recipes": []string{"intro"}}
				if strings.Contains(request.Prompt, "Propose one useful independent") {
					payload = fixtureAuxiliary()
				}
				raw, _ := json.Marshal(payload)
				_ = json.NewEncoder(w).Encode(map[string]string{"response": string(raw)})
			}))
			defer server.Close()
			t.Setenv("MATH_DISCOVERY_OLLAMA_URL", server.URL)
			ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
			defer cancel()
			db := filepath.Join(t.TempDir(), "auxiliary.db")
			check := func(_ context.Context, source, recipe string) FormalProof {
				proof := FormalProof{Status: "error", Source: source, SourceSHA256: sourceDigest(source), Backend: "test-only"}
				if recipe == "intro" {
					proof.RemainingGoals = []string{"n = n"}
				}
				if succeeds && (recipe == "intro_ring" || recipe == "use-auxiliary") {
					proof.Status = "proved"
				}
				return proof
			}
			run := func(resume bool) (TheoremReport, error) {
				return executeTheoremWithChecker(ctx, db, "auxiliary", "fixture", "∀ n : ℤ, n = n", 2, 3, false, resume, "mock-auxiliary", check, true)
			}
			r, err := run(false)
			if err != nil {
				t.Fatal(err)
			}
			if len(r.Attempts) != 2 || proofBudgetUsed(r.Attempts) != 3 || r.Attempts[1].Auxiliary == nil || (r.ProofStatus == "proved") != succeeds {
				t.Fatalf("unexpected auxiliary result: %+v", r)
			}
			a := r.Attempts[1]
			if !succeeds && a.Proof.Backend != "not-run" {
				t.Fatal("unverified lemma used")
			}
			for _, node := range r.GraphNodes {
				if node.ID == a.NodeID && !reflect.DeepEqual(node.DependsOn, []string{"r02-plan", a.Auxiliary.NodeID}) {
					t.Fatalf("missing lemma dependency: %+v", node)
				}
			}
			restored, err := run(true)
			if err != nil || !reflect.DeepEqual(r, restored) {
				t.Fatalf("auxiliary resume mismatch: %v", err)
			}
		})
	}
}
