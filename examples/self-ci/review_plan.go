package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"
)

// reviewPlan is advisory: paths suggest where to inspect, not whether a
// change is safe. It never opens a model or loads source excerpts.
func reviewPlan(paths []string) []string {
	risks := map[string]bool{}
	for _, path := range paths {
		if strings.HasSuffix(path, "_test.go") || strings.HasSuffix(path, ".md") {
			continue
		}
		if strings.HasPrefix(path, "src/") || strings.HasPrefix(path, "plugins/") || (strings.HasSuffix(path, ".go") && !strings.Contains(path, "/")) {
			risks["review-architecture"] = true
		}
		for _, prefix := range []string{"src/worker/", "src/queue/", "src/workflow/", "src/orchestration/", "src/dag/", "src/recovery/", "src/scheduler/", "src/lifecycle/", "src/engine/", "plugins/storage/", "plugins/executor/", "plugins/cache/"} {
			if strings.HasPrefix(path, prefix) {
				risks["review-reliability"] = true
			}
		}
		if strings.HasSuffix(path, ".go") && !strings.Contains(path, "/") {
			risks["review-reliability"] = true
		}
		for _, prefix := range []string{".github/", ".githooks/", ".agents/", "cmd/stepharbor/", "src/httpkit/", "src/service/", "plugins/executor/", "plugins/mcp/", "plugins/llm/", "plugins/recovery/"} {
			if strings.HasPrefix(path, prefix) {
				risks["review-security"] = true
			}
		}
		if path == "go.mod" || path == "go.sum" || strings.HasSuffix(path, "/go.mod") || strings.HasSuffix(path, "/go.sum") {
			risks["review-security"] = true
		}
	}
	roles := make([]string, 0, len(risks))
	for _, role := range reviewRoles {
		if risks[role.name] {
			roles = append(roles, role.name)
		}
	}
	return roles
}

func selectedReviewChecks(selection string) ([]check, error) {
	if strings.TrimSpace(selection) == "" {
		return nil, fmt.Errorf("review requires explicit --roles; run --target review-plan first")
	}
	known := map[string]bool{}
	for _, role := range reviewRoles {
		known[role.name] = true
	}
	var checks []check
	seen := map[string]bool{}
	for _, role := range strings.Split(selection, ",") {
		name := "review-" + strings.TrimSpace(role)
		if !known[name] || seen[name] {
			return nil, fmt.Errorf("unknown or repeated review role %q", role)
		}
		seen[name] = true
		checks = append(checks, check{Name: name})
	}
	return checks, nil
}

func printReviewPlan(ctx context.Context, base string, out io.Writer) error {
	old, err := reviewGit(ctx, ".", 128, "rev-parse", "--verify", "--end-of-options", base+"^{tree}")
	if err != nil {
		return err
	}
	target, err := reviewGit(ctx, ".", 128, "write-tree")
	if err != nil {
		return err
	}
	old, target = strings.TrimSpace(old), strings.TrimSpace(target)
	raw, err := reviewGit(ctx, ".", 48<<10, "diff", "--name-only", "-z", "--no-renames", old, target, "--")
	if err != nil {
		return err
	}
	return json.NewEncoder(out).Encode(struct {
		Base          string   `json:"base_tree"`
		Target        string   `json:"target_tree"`
		Suggested     []string `json:"suggested_roles"`
		ModelRequests int      `json:"model_requests"`
		Note          string   `json:"note"`
	}{old, target, reviewPlan(strings.Split(raw, "\x00")), 0, "Advisory path classification only. Deterministic checks first; explicit model authorization and concrete risk required for review."})
}
