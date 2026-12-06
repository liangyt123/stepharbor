package main

import (
	"testing"

	"stepharbor/plugins/lean"
)

func TestSessionUnsolvedNeverCertifies(t *testing.T) {
	source, err := proofSource("∀ n : ℕ, n + 0 = n", "intro")
	if err != nil {
		t.Fatal(err)
	}
	version := 2
	d := &lean.PublishedDiagnostics{Version: &version, Diagnostics: []lean.Diagnostic{{Severity: 1, Message: "unsolved goals\nn : Nat\n⊢ n + 0 = n"}}}
	p, ok := sessionUnsolved(source, d)
	if !ok || p.Status != "error" || p.Backend != "Mathlib-LSP" || p.SourceSHA256 != sourceDigest(source) || p.StateDisplayHash == "" {
		t.Fatalf("unexpected advisory receipt: %+v", p)
	}
	d.Diagnostics = append(d.Diagnostics, lean.Diagnostic{Severity: 2, Message: "unexpected warning"})
	if _, ok := sessionUnsolved(source, d); ok {
		t.Fatal("ambiguous diagnostics accepted")
	}
	for _, candidate := range []*lean.PublishedDiagnostics{nil, {}, {Diagnostics: []lean.Diagnostic{{Severity: 3, Message: "'research_goal' does not depend on any axioms"}}}} {
		if _, ok := sessionUnsolved(source, candidate); ok {
			t.Fatal("successful or incomplete diagnostic accepted as failed proof")
		}
	}
}
