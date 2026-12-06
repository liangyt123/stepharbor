package main

import (
	"context"
	"crypto/sha256"
	"fmt"
	"time"

	"stepharbor"
	searchpolicy "stepharbor/plugins/search"
	"stepharbor/src/search"
	"stepharbor/src/workflow"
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
	Node   ResearchNode
	Result comparison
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
	return certifyComparison(ctx, c, comparison{Equal: equal, Valid: valid}, prover)
}

func certifyComparison(ctx context.Context, c Candidate, value comparison, prover *leanProver) comparison {
	if value.Valid && prover != nil {
		proof := prover.check(ctx, c)
		value.Proof = &proof
	}
	return value
}

func branchChild() (*workflow.Plan[branch, comparison], error) {
	return branchChildWithProof(nil)
}

func branchChildWithProof(prover *leanProver) (*workflow.Plan[branch, comparison], error) {
	stages := []workflow.Stage[branch]{
		workflow.Transform("verify", func(ctx context.Context, b branch) (branch, error) {
			b.Result = compareCandidate(ctx, b.Node.Candidate, nil)
			return b, nil
		}),
	}
	version := "1"
	if prover != nil {
		version = "2-lean"
		if prover.search {
			version = "3-copilot"
		}
		stages = append(stages, workflow.Transform("formal-proof", func(ctx context.Context, b branch) (branch, error) {
			b.Result = certifyComparison(ctx, b.Node.Candidate, b.Result, prover)
			if err := ctx.Err(); err != nil {
				return b, err
			}
			return b, nil
		}))
	}
	return workflow.Flow("math-comparison", version, func(b branch) comparison { return b.Result }, stages...)
}

func collectBranches(_ context.Context, s State, rows []search.Evaluation[branch, comparison]) (State, error) {
	if s.Seen == nil {
		s.Seen = map[string]bool{}
	}
	s.Accepted, s.Rejected, s.Duplicates, s.Invalid = 0, 0, 0, 0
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
		case !row.Value.Valid:
			n.Status = "invalid"
			s.Invalid++
			s.Evidence = append(s.Evidence, EvidenceRecord{Round: n.Round, Status: n.Status})
		default:
			n.Proof = row.Value.Proof
			key := candidateKey(n.Candidate)
			if s.Seen[key] {
				n.Status = "duplicate"
				s.Duplicates++
				s.Evidence = append(s.Evidence, EvidenceRecord{Round: n.Round, Key: key, Status: n.Status})
				break
			}
			s.Seen[key] = true
			record := recordEvidence(n.Round, key, n.Candidate, row.Value.Equal)
			n.Status = record.Status
			s.Evidence = append(s.Evidence, record)
			if row.Value.Equal {
				s.Accepted++
				if acceptedParent == "" {
					acceptedParent = n.ID
				}
			} else {
				s.Rejected++
				if rejectedParent == "" {
					rejectedParent = n.ID
				}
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
	s.Round++
	s.History = append(s.History, RoundResult{s.Accepted, s.Rejected, s.Duplicates, s.Invalid})
	return s, nil
}

func adaptiveStrategy(model, decisionModel string, offline, feedback bool) search.Strategy[State, branch, comparison] {
	return adaptiveStrategyWithGoals(model, decisionModel, offline, feedback, goalPolicy{})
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

func executeAdaptive(ctx context.Context, db, id string, resume bool, rounds, maxCandidates int, model, decisionModel string, offline, feedback bool, shared ...EvidenceRecord) (State, error) {
	return executeAdaptiveWithProof(ctx, db, id, resume, rounds, maxCandidates, model, decisionModel, offline, feedback, nil, shared...)
}

func executeAdaptiveWithProof(ctx context.Context, db, id string, resume bool, rounds, maxCandidates int, model, decisionModel string, offline, feedback bool, prover *leanProver, shared ...EvidenceRecord) (State, error) {
	return executeAdaptiveConfigured(ctx, db, id, resume, rounds, maxCandidates, model, decisionModel, offline, feedback, prover, goalPolicy{}, shared...)
}

func executeAdaptiveConfigured(ctx context.Context, db, id string, resume bool, rounds, maxCandidates int, model, decisionModel string, offline, feedback bool, prover *leanProver, policy goalPolicy, shared ...EvidenceRecord) (State, error) {
	if rounds < 1 || rounds > 32 || maxCandidates < 1 || maxCandidates > 256 {
		return State{}, fmt.Errorf("adaptive rounds must be 1–32 and candidates 1–256")
	}
	app, err := stepharbor.Open(ctx, stepharbor.Config{Storage: stepharbor.SQLite(db), Workers: 1})
	if err != nil {
		return State{}, err
	}
	defer app.Close()
	child, err := branchChildWithProof(prover)
	if err != nil {
		return State{}, err
	}
	version := fmt.Sprintf("1-%x", sha256.Sum256([]byte(fmt.Sprintf("%d/%d/%t/%t/%q/%q", rounds, maxCandidates, offline, feedback, model, decisionModel))))
	roundTimeout := time.Minute
	if prover != nil {
		version = fmt.Sprintf("2-lean-%x", sha256.Sum256([]byte(version+"/"+prover.identity)))
		roundTimeout = 4 * time.Minute
		if prover.search {
			roundTimeout = 8 * time.Minute
		}
	}
	if policy.enabled {
		version = fmt.Sprintf("3-goals-%x", sha256.Sum256([]byte(fmt.Sprintf("%s/%t", version, policy.jev))))
	}
	h, err := stepharbor.BindSearch(app, "math-adaptive", version, search.Limits{
		MaxRounds: rounds, MaxPerRound: 8, MaxCandidates: maxCandidates, RoundTimeout: roundTimeout,
	}, adaptiveStrategyWithGoals(model, decisionModel, offline, feedback, policy), child)
	if err != nil {
		return State{}, err
	}
	if err := app.Start(ctx); err != nil {
		return State{}, err
	}
	if !resume {
		if err := h.Submit(ctx, id, State{SharedEvidence: shared}); err != nil {
			return State{}, err
		}
	}
	result, err := h.Await(ctx, id)
	if err != nil {
		return State{}, err
	}
	s := result.Data
	s.SearchStatus = string(result.Status)
	s.Issued = result.Issued
	return s, nil
}
