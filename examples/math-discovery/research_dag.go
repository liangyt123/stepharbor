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
type graphInput = searchpolicy.IterationInput[State, branch, comparison, []EvidenceRecord]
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
	version := "1-" + sourceDigest(fmt.Sprintf("%d/%d/%q/%q/%t/%t/%t/%t/%q", rounds, budget, model, decisionModel, offline, feedback, policy.enabled, policy.jev, proofIdentity))
	result, err := searchpolicy.RunExpandingGraph(ctx, stepharbor.Config{Storage: stepharbor.SQLite(db), Workers: workers},
		searchpolicy.GraphRun[graphInput]{
			Name: "math-research-dag", Version: version, ID: id, Resume: resume,
			Limits: dag.Limits{MaxNodes: budget + 2*rounds, MaxParallel: workers},
			Nodes:  []dag.Node[graphInput]{{ID: "r01-plan", Input: graphInput{Kind: "plan", Round: 1, Seed: shared}}},
		}, func(graph **researchGraph) (*workflow.Plan[graphTask, graphOutput], error) {
			return searchpolicy.IterationPlan("math-research-node", "1", searchpolicy.Iteration[State, branch, comparison, []EvidenceRecord]{
				Strategy: strategy,
				Limits:   search.Limits{MaxRounds: rounds, MaxPerRound: 8, MaxCandidates: budget},
				Initial:  func(seed []EvidenceRecord) State { return State{SharedEvidence: seed} },
				Progress: func(s State) (int, int, search.Status) { return s.Round, s.Issued, search.Status(s.SearchStatus) },
				Complete: func(s State, issued int, status search.Status) State {
					s.Issued, s.SearchStatus = issued, string(status)
					return s
				},
				CandidateID: func(b branch) string { return b.Node.ID },
				Verify: func(ctx context.Context, b branch) (comparison, error) {
					return compareCandidate(ctx, b.Node.Candidate, prover), ctx.Err()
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
