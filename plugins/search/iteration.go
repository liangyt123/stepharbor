package search

import (
	"context"
	"fmt"

	"github.com/liangyt123/stepharbor"
	recordcodec "github.com/liangyt123/stepharbor/plugins/codec/record"
	"github.com/liangyt123/stepharbor/src/dag"
	core "github.com/liangyt123/stepharbor/src/search"
	"github.com/liangyt123/stepharbor/src/workflow"
)

// IterationInput contains only a role, candidate index and the initial
// state. Candidate data comes from the durable plan parent, never from
// duplicated copies attached to each branch node.
type IterationInput[S, C, R any] struct {
	Role   string
	Round  int
	Index  int
	Seed   *S
	Result IterationOutput[S, C, R]
}

type IterationOutput[S, C, R any] struct {
	Parents    []string
	State      *S
	Candidates []C
	Receipt    *R
}

// Iteration uses the existing Strategy contract. Generate receives a
// private state pointer and may record planning metadata before returning
// candidates. Update consumes the ordered tail receipts. Width owns domain
// cost accounting (one candidate may need several graph nodes).
type Iteration[S, C, R any] struct {
	Strategy core.Strategy[*S, C, R]
	Width    func(*S, int) int
	Empty    func(*S)
	Verify   func(context.Context, dag.Task[IterationInput[S, C, R], IterationOutput[S, C, R]], C) (R, error)
	Branch   func(round, index int, candidate C) []dag.Node[IterationInput[S, C, R]]
	Final    func(round int, state *S) *dag.Node[IterationInput[S, C, R]]
	Finish   func(context.Context, dag.Task[IterationInput[S, C, R], IterationOutput[S, C, R]], *S) error
}

func roundID(round int, role string) string { return fmt.Sprintf("r%02d-%s", round, role) }

// IterationPlan owns the generic plan/verify/join loop, including arbitrary
// ordered candidate subgraphs and optional domain finalization. Branch
// builders must be deterministic in round/index/candidate, with the plan
// parent first for each candidate node and its required output at the tail.
// A failed runtime node blocks dependents; mathematical failure is a receipt.
func IterationPlan[S, C, R any](name, version string, spec Iteration[S, C, R], graph **stepharbor.GraphHandle[IterationInput[S, C, R], IterationOutput[S, C, R]]) (*workflow.Plan[dag.Task[IterationInput[S, C, R], IterationOutput[S, C, R]], IterationOutput[S, C, R]], error) {
	type input = IterationInput[S, C, R]
	type output = IterationOutput[S, C, R]
	type task = dag.Task[input, output]
	if spec.Width == nil || spec.Empty == nil || spec.Verify == nil || spec.Branch == nil || spec.Strategy.Generate == nil || spec.Strategy.Update == nil || spec.Strategy.Stop == nil || (spec.Final == nil) != (spec.Finish == nil) {
		return nil, fmt.Errorf("search: invalid iteration")
	}
	stateFrom := func(t task) (*S, error) {
		if len(t.Parents) == 0 || t.Parents[0].Value.State == nil {
			return nil, fmt.Errorf("search: missing state parent")
		}
		state := *t.Parents[0].Value.State
		return &state, nil
	}
	return workflow.Flow(recordcodec.RecordOptions{}, name, version, func(t task) output { return t.Input.Result },
		workflow.Transform("research", func(ctx context.Context, t task) (task, error) {
			var out output
			for _, p := range t.Parents {
				out.Parents = append(out.Parents, p.ID)
			}
			round := t.Input.Round
			switch t.Input.Role {
			case "plan":
				var s *S
				if round == 1 && len(t.Parents) == 0 && t.Input.Seed != nil {
					state := *t.Input.Seed
					s = &state
				} else {
					var err error
					s, err = stateFrom(t)
					if err != nil {
						return t, err
					}
				}
				limit := spec.Width(s, round)
				if limit < 0 {
					return t, fmt.Errorf("search: invalid candidate budget")
				}
				var err error
				if limit > 0 {
					out.Candidates, err = spec.Strategy.Candidates(ctx, s, limit)
					if err != nil {
						return t, err
					}
				}
				if len(out.Candidates) == 0 {
					spec.Empty(s)
					if !spec.Strategy.Stop(s) {
						return t, fmt.Errorf("search: empty round must terminate")
					}
				}
				out.State = s
			case "join":
				s, err := stateFrom(t)
				if err != nil {
					return t, err
				}
				if t.Parents[0].ID != roundID(round, "plan") {
					return t, fmt.Errorf("search: wrong plan parent")
				}
				candidates := t.Parents[0].Value.Candidates
				if len(t.Parents) != len(candidates)+1 {
					return t, fmt.Errorf("search: incomplete candidate results")
				}
				rows := make([]core.Evaluation[C, R], len(candidates))
				for i, c := range candidates {
					branch := spec.Branch(round, i, c)
					p := t.Parents[i+1]
					if len(branch) == 0 || p.ID != branch[len(branch)-1].ID || p.Value.Receipt == nil {
						return t, fmt.Errorf("search: missing candidate tail receipt")
					}
					rows[i] = core.Evaluation[C, R]{Candidate: c, Value: *p.Value.Receipt, Index: i}
				}
				out.State, err = spec.Strategy.Update(ctx, s, rows)
				if err != nil {
					return t, err
				}
				if out.State == nil {
					return t, fmt.Errorf("search: missing updated state")
				}
			case "final":
				s, err := stateFrom(t)
				if err != nil || spec.Finish == nil {
					return t, fmt.Errorf("search: invalid finalization")
				}
				if err := spec.Finish(ctx, t, s); err != nil {
					return t, err
				}
				if !spec.Strategy.Stop(s) {
					return t, fmt.Errorf("search: finalization must terminate")
				}
				out.State = s
			default:
				i := t.Input.Index
				if len(t.Parents) == 0 || t.Parents[0].ID != roundID(round, "plan") || i < 0 || i >= len(t.Parents[0].Value.Candidates) {
					return t, fmt.Errorf("search: invalid candidate parent/index")
				}
				c := t.Parents[0].Value.Candidates[i]
				declared := false
				for _, n := range spec.Branch(round, i, c) {
					if n.ID == t.ID && n.Input.Role == t.Input.Role {
						declared = true
						break
					}
				}
				if !declared {
					return t, fmt.Errorf("search: undeclared candidate node")
				}
				receipt, err := spec.Verify(ctx, t, c)
				if err != nil {
					return t, err
				}
				out.Receipt = &receipt
			}
			t.Input.Result = out
			return t, ctx.Err()
		}),
		ExpansionStage("expand", graph, func(t task) ExpansionDecision[input] {
			r := t.Input.Round
			out := t.Input.Result
			if out.State != nil && spec.Strategy.Stop(out.State) {
				return ExpansionDecision[input]{Seal: true}
			}
			switch t.Input.Role {
			case "plan":
				return ExpansionDecision[input]{Nodes: JoinBranches(dag.Node[input]{ID: roundID(r, "join"), Input: input{Role: "join", Round: r}, DependsOn: []string{t.ID}}, out.Candidates, func(i int, c C) []dag.Node[input] {
					return spec.Branch(r, i, c)
				})}
			case "join":
				if spec.Final != nil {
					if node := spec.Final(r, out.State); node != nil {
						return ExpansionDecision[input]{Nodes: []dag.Node[input]{*node}}
					}
				}
				return ExpansionDecision[input]{Nodes: []dag.Node[input]{{ID: roundID(r+1, "plan"), Input: input{Role: "plan", Round: r + 1}, DependsOn: []string{t.ID}}}}
			default:
				return ExpansionDecision[input]{}
			}
		}))
}
