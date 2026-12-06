package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestFormalizationDraft(t *testing.T) {
	statement := "∀ a b c n : ℕ, 0 < a → 0 < b → 0 < c → 2 < n → a ^ n + b ^ n ≠ c ^ n"
	draft := FormalizationDraft{
		Statement:   statement,
		Explanation: "Positive integer solutions do not exist for exponents greater than two.",
		Assumptions: []string{"Positive integers", "Exponent greater than two"},
		Limitations: []string{"An elementary proof is not encoded."},
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		raw, _ := json.Marshal(draft)
		_ = json.NewEncoder(w).Encode(map[string]string{"response": string(raw)})
	}))
	defer server.Close()
	t.Setenv("MATH_DISCOVERY_OLLAMA_URL", server.URL)
	report, err := formalizeQuestion(context.Background(), "fixture", "Find an elementary proof of Fermat's Last Theorem")
	if err != nil || report.Status != "needs-review" || report.ProofStatus != "unverified" || report.StatementSHA256 != sourceDigest(statement) || report.Draft.Statement != statement {
		t.Fatalf("draft=%+v err=%v", report, err)
	}
}

func TestFormalizationRejectsExecutableDraft(t *testing.T) {
	for _, statement := range []string{"True := by sorry", "True\nimport Mathlib", "by exact True", "True; run_tac"} {
		if err := validateFormalizationDraft(FormalizationDraft{Statement: statement, Explanation: "test"}); err == nil {
			t.Fatalf("accepted executable draft %q", statement)
		}
	}
}
