package main

import (
	"context"
	"fmt"

	"stepharbor"
	searchpolicy "stepharbor/plugins/search"
	"stepharbor/src/dag"
	"stepharbor/src/search"
	"stepharbor/src/workflow"
)

type graphOutput = searchpolicy.IterationOutput[State, branch, comparison]
type graphInput = searchpolicy.IterationInput[State, branch, comparison]
type graphTask = dag.Task[graphInput, graphOutput]
type researchGraph = stepharbor.GraphHandle[graphInput, graphOutput]

func executeResearchDAG(ctx context.Context, db, id string, resume bool, rounds, budget int, model, decisionModel string, offline, feedback bool, prover *leanProver, policy goalPolicy, shared ...EvidenceRecord) (State, error) {
	if rounds < 1 || rounds > 32 || budget < 1 || budget > 256 {
		return State{}, fmt.Errorf("adaptive rounds must be 1–32 and candidates 1–256")
	}
	workers := 1
	if offline && prover == nil {
		workers = 2
	}
	strategy := adaptiveStrategyWithGoals(model, decisionModel, offline, feedback, policy)
	proofIdentity := ""
	if prover != nil {
		proofIdentity = prover.identity
	}
	version := "2-" + sourceDigest(fmt.Sprintf("%d/%d/%q/%q/%t/%t/%t/%t/%q", rounds, budget, model, decisionModel, offline, feedback, policy.enabled, policy.jev, proofIdentity))
	result, err := searchpolicy.RunExpandingGraph(ctx, stepharbor.Config{Storage: stepharbor.SQLite(db), Workers: workers},
		searchpolicy.GraphRun[graphInput]{
			Name: "math-research-dag", Version: version, ID: id, Resume: resume,
			Limits: dag.Limits{MaxNodes: budget + 2*rounds, MaxParallel: workers},
			Nodes:  []dag.Node[graphInput]{{ID: "r01-plan", Input: graphInput{Role: "plan", Round: 1, Seed: &State{SharedEvidence: shared}}}},
		}, func(graph **researchGraph) (*workflow.Plan[graphTask, graphOutput], error) {
			limits := search.Limits{MaxRounds: rounds, MaxPerRound: 8, MaxCandidates: budget}
			return searchpolicy.IterationPlan("math-research-node", "2", searchpolicy.Iteration[State, branch, comparison]{
				Strategy: search.Strategy[*State, branch, comparison]{
					Generate: func(ctx context.Context, s *State, width int) ([]branch, error) {
						return strategy.Generate(ctx, *s, width)
					},
					Update: func(ctx context.Context, s *State, rows []search.Evaluation[branch, comparison]) (*State, error) {
						updated, err := strategy.Update(ctx, *s, rows)
						updated.Issued = s.Issued + len(rows)
						_, status := limits.Next(updated.Round, updated.Issued, strategy.Stop(updated))
						updated.SearchStatus = string(status)
						return &updated, err
					},
					Stop: func(s *State) bool { return s.SearchStatus != "" },
				},
				Width: func(s *State, round int) int {
					if s.Round+1 != round || s.Issued < 0 || s.Issued > budget {
						return -1
					}
					return min(limits.MaxPerRound, budget-s.Issued)
				},
				Empty: func(s *State) { s.SearchStatus = string(search.NoCandidates) },
				Verify: func(ctx context.Context, _ graphTask, b branch) (comparison, error) {
					return compareCandidate(ctx, b.Node.Candidate, prover), ctx.Err()
				},
				Branch: func(round, i int, b branch) []dag.Node[graphInput] {
					return []dag.Node[graphInput]{{ID: b.Node.ID, Input: graphInput{Role: "verify", Round: round, Index: i}, DependsOn: []string{fmt.Sprintf("r%02d-plan", round)}}}
				},
			}, graph)
		})
	if err != nil {
		return State{}, err
	}
	topology, final, err := projectGraph(result, func(v graphOutput) []string { return v.Parents }, func(_ string, v graphOutput) bool {
		return v.State != nil && v.State.SearchStatus != ""
	})
	if err != nil {
		return State{}, err
	}
	final.State.GraphNodes = topology
	return *final.State, nil
}
