package search

import (
	"context"
	"fmt"

	"stepharbor"
	"stepharbor/src/dag"
	core "stepharbor/src/search"
	"stepharbor/src/workflow"
)

// IterationInput and IterationOutput retain the checkpoint layout used by
// the original research DAG. Seed is only needed for the first round.
type IterationInput[S, C, R, Seed any] struct {
	Kind   string
	Round  int
	Index  int
	Seed   Seed
	Result IterationOutput[S, C, R]
}

type IterationOutput[S, C, R any] struct {
	Parents    []string
	Branches   []C
	Comparison *R
	State      *S
}

// Iteration supplies domain projections, not another search strategy.
// Generate, Update and Stop come directly from src/search.Strategy.
type Iteration[S, C, R, Seed any] struct {
	Strategy    core.Strategy[S, C, R]
	Limits      core.Limits
	Initial     func(Seed) S
	Progress    func(S) (round, issued int, status core.Status)
	Complete    func(S, int, core.Status) S
	CandidateID func(C) string
	Verify      func(context.Context, C) (R, error)
}

func roundID(round int, role string) string { return fmt.Sprintf("r%02d-%s", round, role) }

// IterationPlan implements plan/verify/join once over the existing DAG
// handle. Role dispatch is internal; applications supply business callbacks.
// A failed DAG node blocks dependents, unlike the legacy joined workflow
// which can deliver failed evaluations to Update.
func IterationPlan[S, C, R, Seed any](name, version string, spec Iteration[S, C, R, Seed], graph **stepharbor.GraphHandle[IterationInput[S, C, R, Seed], IterationOutput[S, C, R]]) (*workflow.Plan[dag.Task[IterationInput[S, C, R, Seed], IterationOutput[S, C, R]], IterationOutput[S, C, R]], error) {
	type input = IterationInput[S, C, R, Seed]
	type output = IterationOutput[S, C, R]
	type task = dag.Task[input, output]
	if spec.Initial == nil || spec.Progress == nil || spec.Complete == nil || spec.CandidateID == nil || spec.Verify == nil || spec.Strategy.Generate == nil || spec.Strategy.Update == nil || spec.Strategy.Stop == nil || spec.Limits.MaxRounds < 1 || spec.Limits.MaxPerRound < 1 || spec.Limits.MaxCandidates < 1 {
		return nil, fmt.Errorf("search: invalid iteration")
	}
	parent := func(t task, id string) (output, error) {
		for _, p := range t.Parents {
			if p.ID == id {
				return p.Value, nil
			}
		}
		return output{}, fmt.Errorf("search: missing parent %s", id)
	}
	previous := func(t task) (S, error) {
		if t.Input.Round == 1 {
			return spec.Initial(t.Input.Seed), nil
		}
		p, err := parent(t, roundID(t.Input.Round-1, "join"))
		if err != nil || p.State == nil {
			var zero S
			return zero, fmt.Errorf("search: missing previous state")
		}
		return *p.State, nil
	}
	return workflow.Flow(name, version, func(t task) output { return t.Input.Result },
		workflow.Transform("research", func(ctx context.Context, t task) (task, error) {
			var out output
			for _, p := range t.Parents {
				out.Parents = append(out.Parents, p.ID)
			}
			switch t.Input.Kind {
			case "plan":
				s, err := previous(t)
				if err != nil {
					return t, err
				}
				round, issued, _ := spec.Progress(s)
				if round+1 != t.Input.Round || issued < 0 || issued > spec.Limits.MaxCandidates {
					return t, fmt.Errorf("search: invalid round state")
				}
				limit := min(spec.Limits.MaxPerRound, spec.Limits.MaxCandidates-issued)
				out.Branches, err = spec.Strategy.Generate(ctx, s, limit)
				if err != nil {
					return t, err
				}
				if len(out.Branches) > limit {
					return t, fmt.Errorf("search: candidate limit exceeded")
				}
				if len(out.Branches) == 0 {
					s = spec.Complete(s, issued, core.NoCandidates)
					out.State = &s
				}
			case "verify", "join":
				p, err := parent(t, roundID(t.Input.Round, "plan"))
				if err != nil {
					return t, err
				}
				if t.Input.Kind == "verify" {
					i := t.Input.Index
					if i < 0 || i >= len(p.Branches) || spec.CandidateID(p.Branches[i]) != t.ID {
						return t, fmt.Errorf("search: candidate identity mismatch")
					}
					value, err := spec.Verify(ctx, p.Branches[i])
					if err != nil {
						return t, err
					}
					out.Comparison = &value
					break
				}
				s, err := previous(t)
				if err != nil {
					return t, err
				}
				_, issued, _ := spec.Progress(s)
				rows := make([]core.Evaluation[C, R], len(p.Branches))
				for i, c := range p.Branches {
					v, err := parent(t, spec.CandidateID(c))
					if err != nil || v.Comparison == nil {
						return t, fmt.Errorf("search: missing candidate result %s", spec.CandidateID(c))
					}
					rows[i] = core.Evaluation[C, R]{Candidate: c, Value: *v.Comparison, Index: i}
				}
				s, err = spec.Strategy.Update(ctx, s, rows)
				if err != nil {
					return t, err
				}
				issued += len(rows)
				round, _, _ := spec.Progress(s)
				s = spec.Complete(s, issued, "")
				var status core.Status
				switch {
				case spec.Strategy.Stop(s):
					status = core.Converged
				case round >= spec.Limits.MaxRounds:
					status = core.RoundLimit
				case issued >= spec.Limits.MaxCandidates:
					status = core.CandidateLimit
				}
				s = spec.Complete(s, issued, status)
				out.State = &s
			default:
				return t, fmt.Errorf("search: unknown iteration role")
			}
			t.Input.Result = out
			return t, ctx.Err()
		}),
		ExpansionStage("expand", graph, func(t task) ExpansionDecision[input] {
			r := t.Input.Round
			out := t.Input.Result
			if out.State != nil {
				if _, _, status := spec.Progress(*out.State); status != "" {
					return ExpansionDecision[input]{Seal: true}
				}
			}
			switch t.Input.Kind {
			case "plan":
				deps := []string{t.ID}
				if r > 1 {
					deps = append(deps, roundID(r-1, "join"))
				}
				return ExpansionDecision[input]{Nodes: JoinBranches(dag.Node[input]{ID: roundID(r, "join"), Input: input{Kind: "join", Round: r, Seed: t.Input.Seed}, DependsOn: deps}, out.Branches, func(i int, c C) []dag.Node[input] {
					return []dag.Node[input]{{ID: spec.CandidateID(c), Input: input{Kind: "verify", Round: r, Index: i}, DependsOn: []string{t.ID}}}
				})}
			case "join":
				return ExpansionDecision[input]{Nodes: []dag.Node[input]{{ID: roundID(r+1, "plan"), Input: input{Kind: "plan", Round: r + 1}, DependsOn: []string{t.ID}}}}
			default:
				return ExpansionDecision[input]{}
			}
		}))
}
