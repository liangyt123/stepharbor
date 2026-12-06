package main

import (
	"context"
	"crypto/sha256"
	"fmt"

	"stepharbor"
	searchpolicy "stepharbor/plugins/search"
	"stepharbor/src/dag"
	"stepharbor/src/search"
	"stepharbor/src/workflow"
)

// DAGNodeReport exposes the actual dependency IDs delivered by BindDAG.
// ResearchNodes remains the domain evidence/lineage projection.
type DAGNodeReport struct {
	ID        string
	DependsOn []string
	Status    dag.Status
}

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
	version := fmt.Sprintf("1-%x", sha256.Sum256([]byte(fmt.Sprintf("%d/%d/%q/%q/%t/%t/%t/%t/%q", rounds, budget, model, decisionModel, offline, feedback, policy.enabled, policy.jev, proofIdentity))))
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
	var final *State
	var topology []DAGNodeReport
	for _, node := range result.Nodes {
		if node.Status != dag.Succeeded {
			return State{}, fmt.Errorf("research DAG node %s %s: %s", node.ID, node.Status, node.Error)
		}
		value := result.Values[node.ID]
		topology = append(topology, DAGNodeReport{ID: node.ID, DependsOn: value.Parents, Status: node.Status})
		if value.State != nil && value.State.SearchStatus != "" {
			if final != nil {
				return State{}, fmt.Errorf("research DAG: multiple terminal states")
			}
			final = value.State
		}
	}
	if final == nil {
		return State{}, fmt.Errorf("research DAG: no terminal research state")
	}
	final.GraphNodes = topology
	return *final, nil
}
