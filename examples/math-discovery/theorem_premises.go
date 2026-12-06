package main

import (
	"context"
	"regexp"
	"strings"
	"time"
)

const maxPremises = 8

var premiseIdentifier = regexp.MustCompile("^[A-Za-z_][A-Za-z0-9_']*(\\.[A-Za-z_][A-Za-z0-9_']*)*$")
var premiseLine = regexp.MustCompile("^([A-Za-z_][A-Za-z0-9_'.]*)[ \\t]*:[ \\t]*[^ \\t]")

func validPremiseName(name string) bool {
	return len(name) <= 160 && premiseIdentifier.MatchString(name)
}

// Parse only named declarations in Lean info messages; local contexts and
// ordinary errors are not premise search results. Lean will still check
// resolution, types and the complete final proof.
func parseLeanPremises(output string) []string {
	var out []string
	seen := map[string]bool{}
	info := false
	for _, line := range strings.Split(output, "\n") {
		line = strings.TrimSpace(line)
		if _, tail, ok := strings.Cut(line, "info:"); ok {
			info = true
			line = strings.TrimSpace(tail)
		} else if strings.Contains(line, "error:") || strings.Contains(line, "warning:") || strings.HasPrefix(line, "⊢") {
			info = false
		}
		if !info {
			continue
		}
		match := premiseLine.FindStringSubmatch(line)
		if len(match) != 2 || !validPremiseName(match[1]) || seen[match[1]] {
			continue
		}
		seen[match[1]] = true
		out = append(out, match[1])
		if len(out) == maxPremises {
			break
		}
	}
	return out
}

// Replay the identical checked prefix with Mathlib's local find tactic.
// A probe is never a proof and does not admit or close the remaining goal.
func (p *leanProver) findPremises(ctx context.Context, source string) []string {
	const receipt = "\n#print axioms research_goal\n"
	if !strings.HasSuffix(source, receipt) {
		return nil
	}
	probe := strings.TrimSuffix(source, receipt) + "\n  find" + receipt
	result := p.runProof(ctx, probe, "error", "Mathlib-find", 20*time.Second)
	return result.Premises
}

func premiseTactic(action string) string {
	kind, name, ok := strings.Cut(action, ":")
	if !ok || (kind != "apply" && kind != "exact") || !validPremiseName(name) {
		return ""
	}
	// Quote every component and force root resolution. No user/model text
	// can introduce a tactic, command, argument, or local identifier.
	parts := strings.Split(name, ".")
	for i, part := range parts {
		parts[i] = "«" + part + "»"
	}
	return kind + " _root_." + strings.Join(parts, ".")
}

func premiseActions(a theoremAttempt) []string {
	var out []string
	for _, name := range a.Proof.Premises[:min(maxPremises, len(a.Proof.Premises))] {
		if validPremiseName(name) {
			out = append(out, "apply:"+name, "exact:"+name)
		}
	}
	return out
}

func allowsPremise(a theoremAttempt, action string) bool {
	if premiseTactic(action) == "" {
		return true
	}
	for _, candidate := range premiseActions(a) {
		if action == candidate {
			return true
		}
	}
	return false
}
