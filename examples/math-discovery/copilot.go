package main

import (
	"context"
	"fmt"
	"github.com/liangyt123/stepharbor/plugins/lean"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// CopilotAttempt preserves the independent search receipt even on fallback.
type CopilotAttempt struct{ Status, Source, SourceSHA256, Diagnostic string }

func validateCopilotProject(project *lean.Project) error {
	raw, err := os.ReadFile(filepath.Join(project.Dir, "lakefile.toml"))
	if err != nil {
		return err
	}
	if !strings.Contains(string(raw), `name = "LeanCopilot"`) {
		return fmt.Errorf("lean-copilot requires the separately prepared LeanCopilot project")
	}
	return nil
}
func copilotSource(src string) string {
	statement, _, _ := strings.Cut(src, " := by\n")
	return "import LeanCopilot\n" + statement + " := by\n  search_proof\n" + strings.TrimPrefix(footer, "\n")
}
func copilotCheck(ctx context.Context, project *lean.Project, src string) (CopilotAttempt, error) {
	search := copilotSource(src)
	r := CopilotAttempt{Status: "unproved", Source: search, SourceSHA256: digest(search)}
	raw, err := resourceCall(ctx, "gpu", func() ([]byte, error) { return leanCheck(ctx, project, search, 30*time.Second) })
	if ctx.Err() != nil {
		return r, ctx.Err()
	}
	r.Diagnostic = string(raw[:min(len(raw), 2048)])
	if err == nil && allowedAxioms(string(raw)) {
		r.Status = "proved"
	} else if err != nil {
		r.Diagnostic = err.Error() + ": " + r.Diagnostic
	} else {
		r.Diagnostic = "missing or unapproved axiom receipt"
	}
	return r, nil
}

// Discovery candidates are typed arithmetic. Run exact counterexample
// checking before invoking Copilot; keep ordinary Lean as independent fallback.
func discoveryCopilot(c Config, project *lean.Project, fallback verifier) verifier {
	return func(ctx context.Context, candidate Candidate) (Receipt, error) {
		if candidate.Equality == nil {
			return fallback(ctx, candidate)
		}
		statement, witness, err := inspectEquality(*candidate.Equality)
		if err != nil || statement != candidate.Statement || witness != nil {
			return fallback(ctx, candidate)
		}
		src, err := source(candidate)
		if err != nil {
			return Receipt{}, err
		}
		progress(c, "LeanCopilot searching proof for arithmetic candidate")
		attempt, err := copilotCheck(ctx, project, src)
		if err != nil {
			return Receipt{}, err
		}
		progress(c, "LeanCopilot result=%s", attempt.Status)
		if attempt.Status == "proved" {
			return Receipt{Status: "proved", FormalStatus: "proved", Source: attempt.Source, SourceSHA256: attempt.SourceSHA256, Diagnostic: attempt.Diagnostic, Search: &attempt}, nil
		}
		receipt, err := fallback(ctx, candidate)
		receipt.Search = &attempt
		return receipt, err
	}
}
