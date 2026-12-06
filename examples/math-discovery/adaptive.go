package main

import (
	"context"
	"fmt"

	searchpolicy "stepharbor/plugins/search"
	"stepharbor/src/search"
)

// ResearchNode records a completed child and the prior branch that informed it.
// IDs are scoped to one research run. Parents always belong to earlier rounds.
type ResearchNode struct {
	ID, Parent, Status, Source string
	Round, Index, Priority     int
	Candidate                  Candidate
	Proof                      *FormalProof
	Plan                       *ResearchPlan
}

type branch struct {
	Node ResearchNode
}

type comparison struct {
	Equal, Valid bool
	Proof        *FormalProof
}

func branchFeedback(s State) string {
	for i := len(s.ResearchNodes) - 1; i >= 0; i-- {
		n := s.ResearchNodes[i]
		if n.ID == s.ResearchParent {
			return fmt.Sprintf("\nPrevious selected polynomial comparison: Left=%v Right=%v status=%s. Produce varied new examples, not equivalent copies.", n.Candidate.Left, n.Candidate.Right, n.Status)
		}
	}
	return ""
}

// selectBranches preserves the selected ranking but does not spend a child
// execution on a valid identity already checked in this or an earlier round.
func selectBranches(s State, limit int) []branch {
	if limit <= 0 {
		return nil
	}
	out := make([]branch, 0, min(limit, len(s.Candidates)))
	local := searchpolicy.Keys[string]{}
	for _, i := range evaluationOrder(s) {
		c := s.Candidates[i]
		if _, valid := verify(c); valid {
			key := candidateKey(c)
			if s.Seen[key] || !local.Admit(key) {
				continue
			}
		}
		source := "rules"
		if len(s.DecisionSources) > 0 {
			source = s.DecisionSources[len(s.DecisionSources)-1]
		}
		priority := 0
		for _, d := range s.Decisions {
			if d.Index == i {
				priority = d.Priority
				break
			}
		}
		out = append(out, branch{Node: ResearchNode{
			ID:     fmt.Sprintf("r%02d-b%02d", s.Round+1, len(out)+1),
			Parent: s.ResearchParent, Round: s.Round + 1, Index: i,
			Priority: priority, Source: source, Candidate: c,
		}})
		if len(out) == limit {
			break
		}
	}
	return out
}

func compareCandidate(ctx context.Context, c Candidate, prover *leanProver) comparison {
	equal, valid := verify(c)
	value := comparison{Equal: equal, Valid: valid}
	if valid && prover != nil {
		proof := prover.check(ctx, c)
		value.Proof = &proof
	}
	return value
}

func collectBranches(_ context.Context, s State, rows []search.Evaluation[branch, comparison]) (State, error) {
	beginRound(&s)
	s.Candidates = nil
	s.Decisions = nil
	acceptedParent, rejectedParent := "", ""
	for _, row := range rows {
		n := row.Candidate.Node
		if n.Round != s.Round+1 || n.Parent != s.ResearchParent {
			return s, fmt.Errorf("branch lineage mismatch")
		}
		s.Candidates = append(s.Candidates, n.Candidate)
		s.Decisions = append(s.Decisions, Decision{Index: n.Index, Priority: n.Priority})
		switch {
		case row.Cancelled:
			n.Status = "cancelled"
		case row.Failed:
			n.Status = "failed"
		default:
			if row.Value.Valid {
				n.Proof = row.Value.Proof
			}
			n.Status = collectEvidence(&s, n.Candidate, row.Value.Equal, row.Value.Valid)
			if n.Status == "accepted" && acceptedParent == "" {
				acceptedParent = n.ID
			} else if n.Status == "rejected" && rejectedParent == "" {
				rejectedParent = n.ID
			}
		}
		s.ResearchNodes = append(s.ResearchNodes, n)
	}
	if len(rows) > 0 {
		if plan := rows[0].Candidate.Node.Plan; plan != nil {
			s.ResearchPlans = append(s.ResearchPlans, *plan)
		}
		s.DecisionSources = append(s.DecisionSources, rows[0].Candidate.Node.Source)
		s.DecisionHistory = append(s.DecisionHistory, append([]Decision(nil), s.Decisions...))
	}
	if acceptedParent != "" {
		s.ResearchParent = acceptedParent
	} else if rejectedParent != "" {
		s.ResearchParent = rejectedParent
	}
	finishRound(&s)
	return s, nil
}

func adaptiveStrategyWithGoals(model, decisionModel string, offline, feedback bool, policy goalPolicy) search.Strategy[State, branch, comparison] {
	return search.Strategy[State, branch, comparison]{
		Generate: func(ctx context.Context, s State, limit int) ([]branch, error) {
			// Do not expand a round that produced no valid new evidence.
			if s.Round > 0 && s.Accepted+s.Rejected == 0 {
				return nil, nil
			}
			// Keep Generate replayable: modifications are local to this round;
			// only the branch values survive in the parent's pending checkpoint.
			s.Decisions = nil
			s.DecisionHistory = nil
			s.DecisionSources = nil
			var plan *ResearchPlan
			if policy.enabled {
				p, err := policy.choose(ctx, s, limit)
				if err != nil {
					return nil, err
				}
				if p.Goal == "" {
					return nil, nil
				}
				plan = &p
				limit = p.Width
				s.ActiveGoal = p.Goal
			}
			if offline && plan != nil {
				s.Candidates = goalFixture(plan.Goal, s.Round)
			} else if offline {
				n := int64(s.Round + 1)
				s.Candidates = []Candidate{{[]int64{1, n}, []int64{1, n, 0}}, {[]int64{n}, []int64{n + 1}}}
			} else {
				var err error
				s, err = generate(ctx, model, s, feedback)
				if err != nil {
					return nil, err
				}
			}
			s, err := decideWithModel(ctx, s, decisionModel, offline, ollamaURL()+"/api/generate")
			if err != nil {
				return nil, err
			}
			branches := selectBranches(s, limit)
			for i := range branches {
				branches[i].Node.Plan = plan
			}
			return branches, nil
		},
		Update: collectBranches,
		Stop: func(s State) bool {
			return policy.enabled && len(missingGoals(s)) == 0
		},
	}
}
