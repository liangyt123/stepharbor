package main

import (
	"strings"

	policy "github.com/liangyt123/stepharbor/plugins/search"
)

// Counts refer to actual planner calls, not unique global states. Deferred
// options and displays never constitute evidence of impossibility.
type ProofPruningStats struct {
	DuplicatePaths, EligibleParents, RepeatedDisplays, StagnantDisplays            int
	DeferredParents, DeferredOptions, ExhaustedParents, CycleDisplays              int
	SelectedParents, BeamWidthPeak, OfferedOptions, SelectedOptions, PlanningCalls int
}

func proofKeys(c Candidate) (string, string, bool) {
	code, err := tacticPath(c.Path)
	return c.Target + ":path:" + c.Path, c.Target + ":code:" + code, err == nil
}

func proofFrontier(s *State, leaf *goal, seen policy.Keys[string]) []Candidate {
	stats := &s.Pruning
	var parents []policy.Branch[[]Candidate]
	history := policy.NewHistory(s.Findings, func(f Finding) policy.StateKey {
		return policy.StateKey{ID: f.Receipt.NodeID, ParentID: f.Candidate.Parent, Fingerprint: f.Receipt.Display}
	})
	widen := false
	for _, f := range s.Findings {
		if _, fixed := proofTemplate(f.Candidate.Path); fixed {
			continue
		}
		if f.Candidate.Auxiliary != nil || f.Candidate.Target != leaf.ID || f.Receipt.Status != "unproved" || f.Receipt.Display == "" || len(strings.Split(f.Candidate.Path, "/")) >= 4 {
			continue
		}
		stats.EligibleParents++
		next := append([]string(nil), actions...)
		for _, name := range f.Receipt.Premises {
			next = append(next, "apply:"+name, "exact:"+name)
		}
		var paths []Candidate
		for _, action := range next {
			c := Candidate{Statement: leaf.Statement, Target: leaf.ID, Path: f.Candidate.Path + "/" + action, Parent: f.Receipt.NodeID}
			a, b, ok := proofKeys(c)
			if !ok {
				continue
			}
			if seen[a] || seen[b] {
				stats.DuplicatePaths++
				continue
			}
			paths = append(paths, c)
		}
		if len(paths) == 0 {
			stats.ExhaustedParents++
			continue
		}
		obs := history.Observe(f, 4)
		score := -len(strings.Split(f.Candidate.Path, "/")) - 2*obs.Visits + min(3, len(f.Receipt.Premises))
		if obs.Repeated {
			stats.RepeatedDisplays++
			score -= 5
		}
		if obs.Stagnant {
			stats.StagnantDisplays++
			score -= 8
			widen = true
		}
		if obs.AncestorCycle {
			stats.CycleDisplays++
			score -= 6
			widen = true
		}
		if obs.HasParent && f.Receipt.GoalCount > 0 && obs.Parent.Receipt.GoalCount > f.Receipt.GoalCount {
			score += 4
		}
		parents = append(parents, policy.Branch[[]Candidate]{Value: paths, Score: score, Visits: obs.Visits})
	}
	selected := policy.Beam(parents, policy.BeamConfig{Min: 2, Max: 6, Widen: widen})
	stats.SelectedParents += len(selected)
	stats.DeferredParents += len(parents) - len(selected)
	stats.BeamWidthPeak = max(stats.BeamWidthPeak, len(selected))
	groups := make([][]Candidate, len(selected))
	for i, b := range selected {
		groups[i] = b
	}
	var out []Candidate
	stats.DeferredOptions += policy.Interleave(groups, 36, func(c Candidate) bool { out = append(out, c); return true })
	return out
}

func countGoals(raw string) int {
	n := 0
	for _, line := range strings.Split(raw, "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "⊢") {
			n++
		}
	}
	return min(n, 4)
}
