package main

import (
	"sort"
	"strings"
)

// Counts are accumulated across actual planner calls, not distinct global
// states. Deferred branches are heuristic choices, never declared impossible.
type ProofPruningStats struct {
	DuplicatePaths    int
	EligibleParents   int
	RepeatedDisplays  int
	StagnantDisplays  int
	DeferredParents   int
	DeferredOptions   int
}

func (s *ProofPruningStats) add(other ProofPruningStats) {
	s.DuplicatePaths += other.DuplicatePaths
	s.EligibleParents += other.EligibleParents
	s.RepeatedDisplays += other.RepeatedDisplays
	s.StagnantDisplays += other.StagnantDisplays
	s.DeferredParents += other.DeferredParents
	s.DeferredOptions += other.DeferredOptions
}

// Preserve the displayed local context and all printed goals, not merely
// the first target. Pretty printing is not a canonical Lean state: hidden
// metavariables and local instances may differ. Use only as a ranking hint.
func leanStateDisplayHash(output string) string {
	const marker = "error: unsolved goals"
	_, tail, ok := strings.Cut(output, marker)
	if !ok || len(tail) > 16<<10 || strings.Count(output, marker) != 1 {
		return ""
	}
	var lines []string
	hasGoal := false
	for _, line := range strings.Split(tail, "\n") {
		line = strings.TrimSpace(line)
		if strings.Contains(line, "Proof.lean:") || strings.Contains(line, "error:") || strings.Contains(line, "warning:") || strings.Contains(line, "info:") {
			break
		}
		if line == "" {
			continue
		}
		hasGoal = hasGoal || strings.HasPrefix(line, "⊢")
		lines = append(lines, line)
	}
	if !hasGoal {
		return ""
	}
	return sourceDigest(strings.Join(lines, "\n"))
}

const continuationBeamWidth = 3

func rankedContinuationParents(previous []theoremAttempt, stats *ProofPruningStats) []theoremAttempt {
	type ranked struct {
		attempt theoremAttempt
		score   int
	}
	byID := map[string]theoremAttempt{}
	seenDisplay := map[string]bool{}
	var choices []ranked
	for _, a := range previous {
		byID[a.NodeID] = a
		if !canContinue(a) {
			continue
		}
		stats.EligibleParents++
		score := -len(strings.Split(a.Recipe, "/"))
		hash := a.Proof.StateDisplayHash
		if hash != "" {
			if seenDisplay[hash] {
				stats.RepeatedDisplays++
				score -= 5
			}
			seenDisplay[hash] = true
		}
		if parent, ok := byID[a.ContinuationOf]; ok {
			if hash != "" && hash == parent.Proof.StateDisplayHash {
				stats.StagnantDisplays++
				score -= 8
			}
			if len(a.Proof.RemainingGoals) < len(parent.Proof.RemainingGoals) {
				score += 4
			}
		}
		// Prefer candidates with actual library matches, without treating
		// a missing match as proof of impossibility.
		score += min(3, len(a.Proof.Premises))
		choices = append(choices, ranked{a, score})
	}
	// Earlier candidates win ties; a shallower productive path can outrank
	// a recent repeated display. Branches beyond the beam remain in history.
	sort.SliceStable(choices, func(i, j int) bool { return choices[i].score > choices[j].score })
	var out []theoremAttempt
	for _, choice := range choices[:min(continuationBeamWidth, len(choices))] {
		out = append(out, choice.attempt)
	}
	stats.DeferredParents += len(choices) - len(out)
	return out
}
