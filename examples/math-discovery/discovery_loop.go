package main

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"stepharbor"
	"stepharbor/src/dag"
	"stepharbor/src/workflow"
)

type DiscoveryFinding struct {
	Round      int
	NodeID     string
	Statement  string
	Proposal   *AuxiliaryProposal
	Status     string
	Proof      *FormalProof
	SkipReason string
}

type DiscoveryReport struct {
	Kind       string
	Topic      string
	Model      string
	Offline    bool
	Rounds     int
	Novelty    string
	Findings   []DiscoveryFinding
	GraphNodes []DAGNodeReport
	Pruning    DiscoveryPruningStats
}

type discoveryInput struct {
	Role   string
	Round  int
	Output discoveryOutput
}

type discoveryOutput struct {
	Proposal   *AuxiliaryProposal
	History    []DiscoveryFinding
	Parents    []string
	SkipReason string
}

type discoveryTask = dag.Task[discoveryInput, discoveryOutput]

type conjectureProposer func(context.Context, []DiscoveryFinding, int) (*AuxiliaryProposal, error)

func conjectureKey(p AuxiliaryProposal) (string, error) {
	statement, err := auxiliaryStatement(p)
	if err != nil {
		return "", err
	}
	// Ignore recipe/use and equality orientation. This is structural
	// deduplication, not equivalence of arbitrary mathematical expressions.
	p.Left, p.Right = p.Right, p.Left
	reversed, err := auxiliaryStatement(p)
	if err != nil {
		return "", err
	}
	if reversed < statement {
		statement = reversed
	}
	return statement, nil
}

func discoveryProposal(ctx context.Context, model, topic string, history []DiscoveryFinding) (*AuxiliaryProposal, error) {
	type hint struct {
		Statement string
		Status    string
	}
	var hints []hint
	for _, old := range history {
		if old.Statement != "" {
			hints = append(hints, hint{old.Statement, old.Status})
		}
	}
	raw, err := json.Marshal(hints)
	if err != nil {
		return nil, err
	}
	prompt := "Propose one independently testable public arithmetic equality related to the topic. Use prior outcomes to change the next direction and avoid repeating earlier conjectures. A failed proof is not a disproof. Do not claim novelty. Return only JSON with Domain (Nat or Int), Left and Right (expressions of x,y, integers 0..1000, +,-,*, parentheses, pow(base, exponent 0..8)), Recipe (ring,norm_num,omega,intro_ring,intro_omega,intro_simp,intro_nlinarith,intro_linarith), Use (exact_search,aesop,simp_all,omega,linarith,nlinarith). At least one variable. Return {} if outside this grammar or no suitable conjecture. Never generate Lean code. Research topic: " + topic + ". Prior checked outcomes: " + string(raw)
	return requestAuxiliary(ctx, model, prompt)
}

func discoveryNodes(rounds int) []dag.Node[discoveryInput] {
	var nodes []dag.Node[discoveryInput]
	var previous []string
	for round := 1; round <= rounds; round++ {
		plan := fmt.Sprintf("r%02d-propose", round)
		check := fmt.Sprintf("r%02d-verify", round)
		nodes = append(nodes,
			dag.Node[discoveryInput]{ID: plan, Input: discoveryInput{Role: "propose", Round: round}, DependsOn: previous},
			dag.Node[discoveryInput]{ID: check, Input: discoveryInput{Role: "verify", Round: round}, DependsOn: []string{plan}},
		)
		previous = []string{check}
	}
	return nodes
}

func executeDiscovery(ctx context.Context, db, id, model, topic string, rounds int, offline, resume bool, prover *leanProver) (DiscoveryReport, error) {
	if !validDraftText(topic, 1000) || rounds < 1 || rounds > 8 {
		return DiscoveryReport{}, fmt.Errorf("discovery requires a 1–1000 character topic and 1–8 rounds")
	}
	if !offline && prover == nil {
		return DiscoveryReport{}, fmt.Errorf("discovery requires Lean")
	}
	identity := "offline"
	propose := func(_ context.Context, _ []DiscoveryFinding, round int) (*AuxiliaryProposal, error) {
		return &AuxiliaryProposal{Domain: "Int", Left: fmt.Sprintf("x+%d", round), Right: fmt.Sprintf("%d+x", round), Recipe: "intro_ring", Use: "exact_search"}, nil
	}
	check := func(_ context.Context, source, _ string) FormalProof {
		return FormalProof{Status: "error", Backend: "offline-fixture", Diagnostic: "Lean not executed", Source: source, SourceSHA256: sourceDigest(source)}
	}
	if !offline {
		identity = prover.identity
		propose = func(ctx context.Context, history []DiscoveryFinding, _ int) (*AuxiliaryProposal, error) {
			return discoveryProposal(ctx, model, topic, history)
		}
		check = func(ctx context.Context, source, _ string) FormalProof {
			return prover.runProof(ctx, source, "proved", "Mathlib", 60*time.Second)
		}
	}
	report, err := executeDiscoveryWith(ctx, db, id, model, topic, rounds, offline, resume, identity, propose, check)
	if err != nil || offline {
		return report, err
	}
	// Reuse the existing environment-scoped knowledge index.
	memory := TheoremReport{Statement: topic}
	for _, f := range report.Findings {
		if f.Status == "proved" && f.Proposal != nil && f.Proof != nil {
			memory.Attempts = append(memory.Attempts, theoremAttempt{Auxiliary: &AuxiliaryReceipt{Proposal: *f.Proposal, NodeID: f.NodeID, Proof: *f.Proof}})
		}
	}
	if err := saveProofMemory(ctx, db, identity, memory); err != nil {
		return report, fmt.Errorf("discovery retained; memory write failed (retry with -resume): %w", err)
	}
	return report, nil
}

func executeDiscoveryWith(ctx context.Context, db, id, model, topic string, rounds int, offline, resume bool, identity string, propose conjectureProposer, check theoremChecker) (DiscoveryReport, error) {
	app, err := stepharbor.Open(ctx, stepharbor.Config{Storage: stepharbor.SQLite(db), Workers: 1})
	if err != nil {
		return DiscoveryReport{}, err
	}
	defer app.Close()
	plan, err := workflow.Flow("discovery-node", "2", func(t discoveryTask) discoveryOutput { return t.Input.Output },
		workflow.Transform("investigate", func(ctx context.Context, t discoveryTask) (discoveryTask, error) {
			var out discoveryOutput
			if len(t.Parents) > 0 {
				out.History = append(out.History, t.Parents[0].Value.History...)
				out.Parents = []string{t.Parents[0].ID}
			}
			switch t.Input.Role {
			case "propose":
				p, err := propose(ctx, out.History, t.Input.Round)
				if err != nil {
					return t, err
				}
				out.SkipReason = "no-valid-proposal"
				if p != nil {
					key, err := conjectureKey(*p)
					if err == nil {
						duplicate := false
						for _, old := range out.History {
							if old.Proposal == nil {
								continue
							}
							oldKey, err := conjectureKey(*old.Proposal)
							if err == nil && key == oldKey {
								duplicate = true
								break
							}
						}
						if !duplicate {
							out.Proposal = p
							out.SkipReason = ""
						} else {
							out.SkipReason = "duplicate"
						}
					}
				}
			case "verify":
				if len(t.Parents) != 1 {
					return t, fmt.Errorf("missing conjecture proposal")
				}
				f := DiscoveryFinding{Round: t.Input.Round, NodeID: t.ID, Status: "skipped", SkipReason: t.Parents[0].Value.SkipReason}
				if p := t.Parents[0].Value.Proposal; p != nil {
					statement, err := auxiliaryStatement(*p)
					if err != nil {
						return t, err
					}
					source, err := auxiliaryProofSource(*p)
					if err != nil {
						return t, err
					}
					var proof FormalProof
					if witness := findArithmeticCounterexample(*p); witness != nil {
						proof = counterexampleReceipt(source, witness)
					} else {
						proof = check(ctx, source, p.Recipe)
					}
					if err := ctx.Err(); err != nil {
						return t, err
					}
					if proof.Source != source || proof.SourceSHA256 != sourceDigest(source) {
						return t, fmt.Errorf("invalid discovery proof receipt")
					}
					f.Statement, f.Proposal, f.Proof, f.Status = statement, p, &proof, "unproved"
					if proof.Counterexample != nil {
						f.Status = "refuted"
					} else if !offline && proof.Status == "proved" {
						f.Status = "proved"
					}
				}
				out.History = append(out.History, f)
			default:
				return t, fmt.Errorf("invalid discovery role")
			}
			t.Input.Output = out
			return t, nil
		}))
	if err != nil {
		return DiscoveryReport{}, err
	}
	version := "2-" + sourceDigest(fmt.Sprintf("%q/%q/%d/%t/%q", topic, model, rounds, offline, identity))
	graph, err := stepharbor.BindDAG(app, "math-discovery-loop", version, dag.Limits{MaxNodes: 2 * rounds, MaxParallel: 1}, plan)
	if err != nil {
		return DiscoveryReport{}, err
	}
	if err := app.Start(ctx); err != nil {
		return DiscoveryReport{}, err
	}
	if !resume {
		if err := graph.Submit(ctx, id, discoveryNodes(rounds)); err != nil {
			return DiscoveryReport{}, err
		}
	}
	result, err := graph.Await(ctx, id)
	if err != nil {
		return DiscoveryReport{}, err
	}
	report := DiscoveryReport{Kind: "autonomous-discovery", Topic: topic, Model: model, Offline: offline, Rounds: rounds, Novelty: "not-assessed"}
	for _, n := range result.Nodes {
		if n.Status != dag.Succeeded {
			return DiscoveryReport{}, fmt.Errorf("discovery node %s %s: %s", n.ID, n.Status, n.Error)
		}
		v := result.Values[n.ID]
		report.GraphNodes = append(report.GraphNodes, DAGNodeReport{ID: n.ID, DependsOn: v.Parents, Status: n.Status})
		if n.ID == fmt.Sprintf("r%02d-verify", rounds) {
			report.Findings = v.History
		}
	}
	if len(report.Findings) != rounds || len(report.GraphNodes) != 2*rounds {
		return DiscoveryReport{}, fmt.Errorf("incomplete discovery report")
	}
	for _, f := range report.Findings {
		switch {
		case f.Status == "refuted":
			report.Pruning.Counterexamples++
		case f.SkipReason == "duplicate":
			report.Pruning.Duplicates++
		case f.Status == "skipped":
			report.Pruning.InvalidOrEmpty++
		default:
			report.Pruning.ProofAttempts++
		}
	}
	return report, nil
}

type DiscoveryPruningStats struct {
	Counterexamples int
	Duplicates      int
	InvalidOrEmpty  int
	ProofAttempts   int
}
