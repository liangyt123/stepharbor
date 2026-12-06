package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"stepharbor/plugins/lean"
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
	raw, err := project.Check(ctx, search, 30*time.Second)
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
