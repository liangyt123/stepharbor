package main

import (
	"context"
	"strings"
	"time"

	"stepharbor/plugins/lean"
)

// The example owns the mathematical interpretation of diagnostic messages
// and requires standalone Lean certification of every successful proof.
type leanDiagnosticSession struct {
	session *lean.Session
}

func startLeanDiagnosticSession(ctx context.Context, p *leanProver) *leanDiagnosticSession {
	session := lean.OpenSession(ctx, p.project, p.lake)
	if session == nil {
		return nil
	}
	return &leanDiagnosticSession{session: session}
}

func (s *leanDiagnosticSession) close() {
	s.session.Close()
}

func sessionUnsolved(source string, d *lean.PublishedDiagnostics) (FormalProof, bool) {
	if d == nil {
		return FormalProof{}, false
	}
	var unsolved string
	for _, diagnostic := range d.Diagnostics {
		if diagnostic.Severity != 1 && diagnostic.Severity != 2 {
			continue
		}
		message := strings.TrimSpace(diagnostic.Message)
		if diagnostic.Severity == 1 && strings.HasPrefix(message, "unsolved goals") && unsolved == "" {
			unsolved = message
			continue
		}
		// Any extra error/warning is ambiguous. The independent CLI
		// is the authority, especially for malformed source.
		return FormalProof{}, false
	}
	goals := remainingLeanGoals(unsolved)
	if len(goals) == 0 || len(unsolved) > 16<<10 {
		return FormalProof{}, false
	}
	return FormalProof{Status: "error", Source: source, SourceSHA256: sourceDigest(source), Backend: "Mathlib-LSP", Diagnostic: unsolved, RemainingGoals: goals, StateDisplayHash: leanStateDisplayHash("error: " + unsolved)}, true
}

func (s *leanDiagnosticSession) failedProof(ctx context.Context, source string) (FormalProof, bool) {
	if !strings.HasPrefix(source, "import Mathlib\n") || !strings.HasSuffix(source, "\n#print axioms research_goal\n") {
		return FormalProof{}, false
	}
	probeCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	d, err := s.session.Diagnostics(probeCtx, source)
	if err != nil {
		s.close()
		return FormalProof{}, false
	}
	proof, ok := sessionUnsolved(source, d)
	if !ok {
		return FormalProof{}, false
	}
	// Reuse the same document and imports for the local premise probe.
	// The probe cannot certify a proof or overwrite the original receipt.
	const receipt = "\n#print axioms research_goal\n"
	probe := strings.TrimSuffix(source, receipt) + "\n  find" + receipt
	d, err = s.session.Diagnostics(probeCtx, probe)
	if err != nil {
		s.close()
		return FormalProof{}, false
	}
	if d != nil {
		var messages []string
		for _, diagnostic := range d.Diagnostics {
			if diagnostic.Severity == 3 {
				messages = append(messages, "info: "+diagnostic.Message)
			}
		}
		proof.Premises = parseLeanPremises(strings.Join(messages, "\n"))
	}
	return proof, true
}
