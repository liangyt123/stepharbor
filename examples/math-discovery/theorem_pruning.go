package main

import (
	"sort"
	"strings"
)

// Counts are accumulated across actual planner calls, not distinct global
// states. Deferred branches are heuristic choices, never declared impossible.
type ProofPruningStats struct {
	DuplicatePaths   int
	EligibleParents  int
	RepeatedDisplays int
	StagnantDisplays int
	DeferredParents  int
	DeferredOptions  int
	ExhaustedParents int
	CycleDisplays    int
	SelectedParents  int
	BeamWidthPeak    int
	OfferedOptions   int
	SelectedOptions  int
	PlanningCalls    int
}

func (s *ProofPruningStats) add(other ProofPruningStats) {
	s.DuplicatePaths += other.DuplicatePaths
	s.EligibleParents += other.EligibleParents
	s.RepeatedDisplays += other.RepeatedDisplays
	s.StagnantDisplays += other.StagnantDisplays
	s.DeferredParents += other.DeferredParents
	s.DeferredOptions += other.DeferredOptions
	s.ExhaustedParents += other.ExhaustedParents
	s.CycleDisplays += other.CycleDisplays
	s.SelectedParents += other.SelectedParents
	s.BeamWidthPeak = max(s.BeamWidthPeak, other.BeamWidthPeak)
	s.OfferedOptions += other.OfferedOptions
	s.SelectedOptions += other.SelectedOptions
	s.PlanningCalls += other.PlanningCalls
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

const minContinuationBeam = 2
const maxContinuationBeam = 6

// A parent is only eligible for the frontier if it has at least one
// untried, nonduplicate rendered continuation. No display hash is used
// as proof of semantic equivalence.
func remainingContinuationActions(a theoremAttempt, tried map[string]bool) []string {
	var out []string
	for _, action := range append(premiseActions(a), continuationActions...) {
		code, err := recipeTactics(a.Recipe + "/" + action)
		if err == nil && !tried[code] {
			out = append(out, action)
		}
	}
	return out
}

func triedProofCode(previous []theoremAttempt) map[string]bool {
	out := map[string]bool{}
	for _, a := range previous {
		if code, err := recipeTactics(a.Recipe); err == nil {
			out[code] = true
		}
	}
	return out
}

func rankedContinuationParents(previous []theoremAttempt, stats *ProofPruningStats) []theoremAttempt {
	type ranked struct {
		attempt theoremAttempt
		score   int
		visits  int
	}
	byID := map[string]theoremAttempt{}
	visits := map[string]int{}
	for _, a := range previous {
		byID[a.NodeID] = a
		if a.ContinuationOf != "" {
			visits[a.ContinuationOf]++
		}
	}
	tried := triedProofCode(previous)
	seenDisplay := map[string]bool{}
	var choices []ranked
	for _, a := range previous {
		if !canContinue(a) {
			continue
		}
		stats.EligibleParents++
		if len(remainingContinuationActions(a, tried)) == 0 {
			stats.ExhaustedParents++
			continue
		}
		score := -len(strings.Split(a.Recipe, "/")) - 2*visits[a.NodeID]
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
			// Detect a repeated display farther up this path. Cap traversal
			// even if a malformed imported receipt contains a parent cycle.
			ancestorID := parent.ContinuationOf
			for depth := 0; depth < maxProofSteps && ancestorID != ""; depth++ {
				ancestor, ok := byID[ancestorID]
				if !ok {
					break
				}
				if hash != "" && hash == ancestor.Proof.StateDisplayHash {
					stats.CycleDisplays++
					score -= 6
					break
				}
				ancestorID = ancestor.ContinuationOf
			}
		}
		score += min(3, len(a.Proof.Premises))
		choices = append(choices, ranked{a, score, visits[a.NodeID]})
	}
	sort.SliceStable(choices, func(i, j int) bool { return choices[i].score > choices[j].score })
	// Widen when the frontier contains repeated/stagnant displays or
	// many competing prefixes. This is bounded exploration, not a proof
	// of completeness. Always leave one slot for a less-visited branch
	// if there are more eligible prefixes than the current beam.
	width := minContinuationBeam + len(choices)/3
	if stats.StagnantDisplays+stats.CycleDisplays > 0 {
		width++
	}
	width = min(len(choices), maxContinuationBeam, width)
	var out []theoremAttempt
	if width > 0 {
		for _, choice := range choices[:width] {
			out = append(out, choice.attempt)
		}
		if len(choices) > width {
			explore := width - 1
			for i := width; i < len(choices); i++ {
				if choices[i].visits < choices[explore].visits {
					explore = i
				}
			}
			out[width-1] = choices[explore].attempt
		}
	}
	stats.SelectedParents += len(out)
	stats.DeferredParents += len(choices) - len(out)
	stats.BeamWidthPeak = max(stats.BeamWidthPeak, len(out))
	return out
}
