package main

import (
	"context"
	"sort"
)

// Decision is an advisory presentation priority, not a probability of truth.
type Decision struct {
	Index    int
	Priority int
}

func decide(_ context.Context, s State) (State, error) {
	s.Decisions = make([]Decision, 0, len(s.Candidates))
	for i, c := range s.Candidates {
		p := 0
		if len(c.Left) > 0 && len(c.Left) <= 9 && len(c.Right) > 0 && len(c.Right) <= 9 {
			p = 1
			if !s.Seen[candidateKey(c)] {
				p = 2
			}
		}
		s.Decisions = append(s.Decisions, Decision{Index: i, Priority: p})
	}
	sort.SliceStable(s.Decisions, func(i, j int) bool { return s.Decisions[i].Priority > s.Decisions[j].Priority })
	s.DecisionHistory = append(s.DecisionHistory, append([]Decision(nil), s.Decisions...))
	return s, nil
}
