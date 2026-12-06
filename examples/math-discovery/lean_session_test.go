package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func TestLeanRPCFrame(t *testing.T) {
	var b bytes.Buffer
	value := map[string]any{"jsonrpc": "2.0", "id": 7, "result": map[string]string{"goal": "⊢ True"}}
	if err := writeLeanRPC(&b, value); err != nil {
		t.Fatal(err)
	}
	m, err := readLeanRPC(bufio.NewReader(&b))
	if err != nil || string(m.ID) != "7" || !strings.Contains(string(m.Result), "⊢ True") {
		t.Fatalf("message=%+v err=%v", m, err)
	}
	for _, malformed := range []string{"Content-Length: -1\r\n\r\n", "Content-Length: 999999999\r\n\r\n", "Content-Length: 2\r\nContent-Length: 2\r\n\r\n{}", "\r\n"} {
		if _, err := readLeanRPC(bufio.NewReader(strings.NewReader(malformed))); err == nil {
			t.Fatalf("accepted malformed RPC: %q", malformed)
		}
	}
}

func TestSessionUnsolvedNeverCertifies(t *testing.T) {
	source, err := proofSource("∀ n : ℕ, n + 0 = n", "intro")
	if err != nil {
		t.Fatal(err)
	}
	version := 2
	d := &leanPublishedDiagnostics{Version: &version, Diagnostics: []leanDiagnostic{{Severity: 1, Message: "unsolved goals\nn : Nat\n⊢ n + 0 = n"}}}
	p, ok := sessionUnsolved(source, d)
	if !ok || p.Status != "error" || p.Backend != "Mathlib-LSP" || p.SourceSHA256 != sourceDigest(source) || p.StateDisplayHash == "" {
		t.Fatalf("unexpected advisory receipt: %+v", p)
	}
	d.Diagnostics = append(d.Diagnostics, leanDiagnostic{Severity: 2, Message: "unexpected warning"})
	if _, ok := sessionUnsolved(source, d); ok {
		t.Fatal("ambiguous diagnostics accepted")
	}
	for _, candidate := range []*leanPublishedDiagnostics{nil, {}, {Diagnostics: []leanDiagnostic{{Severity: 3, Message: "'research_goal' does not depend on any axioms"}}}} {
		if _, ok := sessionUnsolved(source, candidate); ok {
			t.Fatal("successful or incomplete diagnostic accepted as failed proof")
		}
	}
}

func TestLeanDiagnosticVersionJSON(t *testing.T) {
	var d leanPublishedDiagnostics
	if err := json.Unmarshal([]byte(`{"uri":"file:///Proof.lean","version":3,"diagnostics":[{"severity":1,"message":"unsolved goals"}]}`), &d); err != nil || d.Version == nil || *d.Version != 3 || len(d.Diagnostics) != 1 {
		t.Fatalf("diagnostics=%+v err=%v", d, err)
	}
}
