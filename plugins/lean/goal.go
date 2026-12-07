package lean

import (
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

//go:embed goal_probe.lean
var goalProbe string

// ClosedGoal describes a pretty rendering of a proposition closed by Lean's
// own expression abstraction. It is not a proof or a serialized Expr.
type ClosedGoal struct {
	Statement  string
	LocalCount int
}

// ProbeGoal accepts only trusted imports/options and a trusted unfinished
// theorem body. It appends a fixed tactic that reads one goal in Lean's
// actual context. No caller-supplied tactic or diagnostic is evaluated.
func (p Project) ProbeGoal(ctx context.Context, header, body string, timeout time.Duration) (ClosedGoal, error) {
	if len(header)+len(body) > 32<<10 || strings.TrimSpace(body) == "" {
		return ClosedGoal{}, fmt.Errorf("lean: invalid probe source size")
	}
	source := header + "\n" + goalProbe + "\n" + strings.TrimRight(body, "\n") + "\n  stepharbor_capture_goal\n"
	raw, err := p.Check(ctx, source, timeout)
	if ctx.Err() != nil {
		return ClosedGoal{}, ctx.Err()
	}
	// The goal is deliberately left unfinished. A successful theorem check
	// is not the expected result of this advisory probe.
	if err == nil {
		return ClosedGoal{}, fmt.Errorf("lean: probe unexpectedly completed")
	}
	goal, parseErr := parseClosedGoal(string(raw))
	if parseErr != nil {
		return ClosedGoal{}, fmt.Errorf("%w: %.2048s", parseErr, raw)
	}
	return goal, nil
}

func parseClosedGoal(raw string) (ClosedGoal, error) {
	const marker = "STEPHARBOR_GOAL "
	var goal ClosedGoal
	count := 0
	for _, line := range strings.Split(raw, "\n") {
		prefix, payload, ok := strings.Cut(line, marker)
		if !ok || (prefix != "" && !strings.HasSuffix(prefix, ": info: ") && prefix != "info: ") {
			continue
		}
		count++
		if count != 1 || len(payload) > 16384 {
			return ClosedGoal{}, fmt.Errorf("lean: ambiguous goal probe")
		}
		dec := json.NewDecoder(strings.NewReader(payload))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&goal); err != nil {
			return ClosedGoal{}, fmt.Errorf("lean: malformed goal probe: %w", err)
		}
		// Require a single complete JSON object, not a prefix of other data.
		if strings.TrimSpace(payload[int(dec.InputOffset()):]) != "" {
			return ClosedGoal{}, fmt.Errorf("lean: trailing goal probe data")
		}
	}
	if count != 1 || goal.LocalCount < 0 || goal.LocalCount > 16 || strings.TrimSpace(goal.Statement) == "" || len(goal.Statement) > 4096 {
		return ClosedGoal{}, fmt.Errorf("lean: no bounded closed goal")
	}
	return goal, nil
}
