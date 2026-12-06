package main

import (
	"context"
	"crypto/sha256"
	"fmt"
	"time"

	"stepharbor"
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

type graphOutput struct {
	Parents    []string
	Branches   []branch
	Comparison *comparison
	State      *State
}

type graphInput struct {
	Kind   string
	Round  int
	Index  int
	Seed   []EvidenceRecord
	Result graphOutput
}

type graphTask = dag.Task[graphInput, graphOutput]
type researchGraph = stepharbor.GraphHandle[graphInput, graphOutput]

func planID(round int) string { return fmt.Sprintf("r%02d-plan", round) }
func joinID(round int) string { return fmt.Sprintf("r%02d-join", round) }

// Every expansion is one atomic Append with stable node IDs. A retry after
// an ambiguous response consults the durable topology before retrying.
// The preceding workflow step has already checkpointed the batch's inputs.
func appendResearch(ctx context.Context, graph *researchGraph, id string, nodes []dag.Node[graphInput]) error {
	present := func() (int, error) {
		s, err := graph.Snapshot(ctx, id)
		if err != nil {
			return 0, err
		}
		ids := make(map[string]bool, len(s.Nodes))
		for _, node := range s.Nodes {
			ids[node.ID] = true
		}
		count := 0
		for _, node := range nodes {
			if ids[node.ID] {
				count++
			}
		}
		return count, nil
	}
	count, err := present()
	if err != nil {
		return err
	}
	if count == len(nodes) {
		return nil
	}
	if count != 0 {
		return fmt.Errorf("research DAG: partially present expansion")
	}
	if err := graph.Append(ctx, id, nodes); err != nil {
		if count, checkErr := present(); checkErr == nil && count == len(nodes) {
			return nil
		}
		return err
	}
	return nil
}

func previousState(t graphTask) (State, error) {
	if t.Input.Round == 1 {
		return State{SharedEvidence: t.Input.Seed}, nil
	}
	for _, p := range t.Parents {
		if p.ID == joinID(t.Input.Round-1) && p.Value.State != nil {
			return *p.Value.State, nil
		}
	}
	return State{}, fmt.Errorf("research DAG: previous round state missing")
}

func plannedBranches(t graphTask) ([]branch, error) {
	for _, p := range t.Parents {
		if p.ID == planID(t.Input.Round) {
			return p.Value.Branches, nil
		}
	}
	return nil, fmt.Errorf("research DAG: missing plan")
}

func researchStop(s State, strategy search.Strategy[State, branch, comparison], rounds, budget int) string {
	switch {
	case strategy.Stop(s):
		return string(search.Converged)
	case s.Round >= rounds:
		return string(search.RoundLimit)
	case s.Issued >= budget:
		return string(search.CandidateLimit)
	default:
		return ""
	}
}

func graphRoundNodes(t graphTask) []dag.Node[graphInput] {
	branches := t.Input.Result.Branches
	round := t.Input.Round
	nodes := make([]dag.Node[graphInput], 0, len(branches)+1)
	deps := []string{t.ID}
	if round > 1 {
		deps = append(deps, joinID(round-1))
	}
	for i, b := range branches {
		nodes = append(nodes, dag.Node[graphInput]{
			ID: b.Node.ID, Input: graphInput{Kind: "verify", Round: round, Index: i},
			DependsOn: []string{t.ID},
		})
		deps = append(deps, b.Node.ID)
	}
	nodes = append(nodes, dag.Node[graphInput]{
		ID: joinID(round), Input: graphInput{Kind: "join", Round: round, Seed: t.Input.Seed},
		DependsOn: deps,
	})
	return nodes
}

func researchGraphPlan(strategy search.Strategy[State, branch, comparison], rounds, budget int, prover *leanProver, graph **researchGraph) (*workflow.Plan[graphTask, graphOutput], error) {
	// Compute a node result, then durably checkpoint it before expanding.
	// No graph dependency or ready queue is maintained in application memory.
	return workflow.Flow("math-research-node", "1", func(t graphTask) graphOutput { return t.Input.Result },
		workflow.Transform("research", func(ctx context.Context, t graphTask) (graphTask, error) {
			result := graphOutput{}
			for _, p := range t.Parents {
				result.Parents = append(result.Parents, p.ID)
			}
			switch t.Input.Kind {
			case "plan":
				s, err := previousState(t)
				if err != nil {
					return t, err
				}
				if s.Round+1 != t.Input.Round {
					return t, fmt.Errorf("research DAG: wrong round")
				}
				limit := min(8, budget-s.Issued)
				branches, err := strategy.Generate(ctx, s, limit)
				if err != nil {
					return t, err
				}
				if len(branches) > limit {
					return t, fmt.Errorf("research DAG: candidate budget exceeded")
				}
				result.Branches = branches
				if len(branches) == 0 {
					s.SearchStatus = string(search.NoCandidates)
					result.State = &s
				}
			case "verify":
				branches, err := plannedBranches(t)
				if err != nil {
					return t, err
				}
				if t.Input.Index < 0 || t.Input.Index >= len(branches) || branches[t.Input.Index].Node.ID != t.ID {
					return t, fmt.Errorf("research DAG: candidate identity mismatch")
				}
				c := branches[t.Input.Index].Node.Candidate
				equal, valid := verify(c)
				value := comparison{Equal: equal, Valid: valid}
				if valid && prover != nil {
					proof := prover.check(ctx, c)
					value.Proof = &proof
				}
				result.Comparison = &value
			case "join":
				s, err := previousState(t)
				if err != nil {
					return t, err
				}
				branches, err := plannedBranches(t)
				if err != nil {
					return t, err
				}
				values := map[string]*comparison{}
				for _, p := range t.Parents {
					if p.Value.Comparison != nil {
						values[p.ID] = p.Value.Comparison
					}
				}
				rows := make([]search.Evaluation[branch, comparison], len(branches))
				for i, b := range branches {
					value := values[b.Node.ID]
					if value == nil {
						return t, fmt.Errorf("research DAG: missing candidate result %s", b.Node.ID)
					}
					rows[i] = search.Evaluation[branch, comparison]{Candidate: b, Value: *value, Index: i}
				}
				s, err = strategy.Update(ctx, s, rows)
				if err != nil {
					return t, err
				}
				s.Issued += len(rows)
				s.SearchStatus = researchStop(s, strategy, rounds, budget)
				result.State = &s
			default:
				return t, fmt.Errorf("research DAG: unknown node kind")
			}
			if err := ctx.Err(); err != nil {
				return t, err
			}
			t.Input.Result = result
			return t, nil
		}),
		workflow.Transform("expand", func(ctx context.Context, t graphTask) (graphTask, error) {
			r := t.Input.Result
			if r.State != nil && r.State.SearchStatus != "" {
				return t, (*graph).Seal(ctx, t.GraphID)
			}
			switch t.Input.Kind {
			case "plan":
				return t, appendResearch(ctx, *graph, t.GraphID, graphRoundNodes(t))
			case "join":
				next := t.Input.Round + 1
				nodes := []dag.Node[graphInput]{{
					ID: planID(next), Input: graphInput{Kind: "plan", Round: next},
					DependsOn: []string{t.ID},
				}}
				return t, appendResearch(ctx, *graph, t.GraphID, nodes)
			default:
				return t, nil
			}
		}))
}

// An unsealed graph with only terminal nodes cannot expand again. Seal it
// for observation if a failed planner/join could not reach its expansion
// step. Scheduling and dependency release remain entirely in StepHarbor.
func awaitResearchGraph(ctx context.Context, graph *researchGraph, id string) (dag.Result[graphOutput], error) {
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	for {
		s, err := graph.Snapshot(ctx, id)
		if err != nil {
			return dag.Result[graphOutput]{}, err
		}
		if s.Done() {
			return graph.Await(ctx, id)
		}
		if !s.Sealed && len(s.Nodes) > 0 && s.Terminal == len(s.Nodes) {
			if err := graph.Seal(ctx, id); err != nil {
				return dag.Result[graphOutput]{}, err
			}
			continue
		}
		select {
		case <-ctx.Done():
			return dag.Result[graphOutput]{}, ctx.Err()
		case <-ticker.C:
		}
	}
}

func executeResearchDAG(ctx context.Context, db, id string, resume bool, rounds, budget int, model, decisionModel string, offline, feedback bool, prover *leanProver, policy goalPolicy, shared ...EvidenceRecord) (State, error) {
	if rounds < 1 || rounds > 32 || budget < 1 || budget > 256 {
		return State{}, fmt.Errorf("adaptive rounds must be 1–32 and candidates 1–256")
	}
	workers := 1
	if offline && prover == nil {
		workers = 2
	}
	app, err := stepharbor.Open(ctx, stepharbor.Config{Storage: stepharbor.SQLite(db), Workers: workers})
	if err != nil {
		return State{}, err
	}
	defer app.Close()
	strategy := adaptiveStrategyWithGoals(model, decisionModel, offline, feedback, policy)
	var graph *researchGraph
	child, err := researchGraphPlan(strategy, rounds, budget, prover, &graph)
	if err != nil {
		return State{}, err
	}
	proofIdentity := ""
	if prover != nil {
		proofIdentity = prover.identity
	}
	version := fmt.Sprintf("1-%x", sha256.Sum256([]byte(fmt.Sprintf("%d/%d/%q/%q/%t/%t/%t/%t/%q", rounds, budget, model, decisionModel, offline, feedback, policy.enabled, policy.jev, proofIdentity))))
	graph, err = stepharbor.BindDAG(app, "math-research-dag", version, dag.Limits{
		MaxNodes: budget + 2*rounds, MaxParallel: workers,
	}, child)
	if err != nil {
		return State{}, err
	}
	if err := app.Start(ctx); err != nil {
		return State{}, err
	}
	if !resume {
		if err := graph.Create(ctx, id, []dag.Node[graphInput]{{ID: planID(1), Input: graphInput{Kind: "plan", Round: 1, Seed: shared}}}); err != nil {
			return State{}, err
		}
	}
	result, err := awaitResearchGraph(ctx, graph, id)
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
