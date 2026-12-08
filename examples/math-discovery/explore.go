package main

import (
	"context"
	"encoding/json"
	"fmt"
	"math/big"
	"strings"
	"time"
	"unicode/utf8"

	recordcodec "github.com/liangyt123/stepharbor/plugins/codec/record"
	"github.com/liangyt123/stepharbor/plugins/sage"
	policy "github.com/liangyt123/stepharbor/plugins/search"
	"github.com/liangyt123/stepharbor/src/dag"
	"github.com/liangyt123/stepharbor/src/workflow"
)

type PowerExample struct {
	X, Y, Z int64
	N       int
}
type PowerCheck struct {
	Input PowerExample
	Equal bool
}

func checkPower(e PowerExample) (PowerCheck, error) {
	if e.X < 1 || e.X > 10000 || e.Y < 1 || e.Y > 10000 || e.Z < 1 || e.Z > 10000 || e.N < 1 || e.N > 32 {
		return PowerCheck{}, fmt.Errorf("power experiment outside bounds")
	}
	pow := func(x int64) *big.Int { return new(big.Int).Exp(big.NewInt(x), big.NewInt(int64(e.N)), nil) }
	return PowerCheck{e, new(big.Int).Add(pow(e.X), pow(e.Y)).Cmp(pow(e.Z)) == 0}, nil
}

type explorationReply struct {
	Text        string `schema:"required"`
	Experiments []PowerExample
	Math        *sage.Request
}
type Exploration struct {
	Text         string
	Checks       []PowerCheck
	Sweep        *FermatSweep
	MathRequest  *sage.Request
	MathEvidence *sage.Receipt
}
type exploreInput struct {
	Role   string
	Round  int
	Result Exploration
}
type exploreTask = dag.Task[exploreInput, Exploration]
type ExplorationReport struct {
	Kind, Topic, ProofStatus, Novelty string
	Offline                           bool
	Graph                             dag.GraphSnapshot
	Values                            map[string]Exploration
	Dependencies                      map[string][]string
	SageEnabled                       bool
}

func validateExplorationReply(reply explorationReply) error {
	if strings.TrimSpace(reply.Text) == "" || !utf8.ValidString(reply.Text) || utf8.RuneCountInString(reply.Text) > 1500 || len(reply.Experiments) > 4 {
		return fmt.Errorf("invalid exploration reply: expected nonempty Text up to 1500 characters and at most 4 Experiments")
	}
	if reply.Math != nil {
		if err := reply.Math.Validate(); err != nil {
			return err
		}
	}
	for _, e := range reply.Experiments {
		if _, err := checkPower(e); err != nil {
			return err
		}
	}
	return nil
}

func explore(ctx context.Context, c Config, question string, ask func(context.Context, string) (explorationReply, error), routed ...func(context.Context, string, string) (explorationReply, error)) (ExplorationReport, error) {
	if err := c.prepareParallel(); err != nil {
		return ExplorationReport{}, err
	}
	if !validText(question, 1000) || c.Rounds < 1 || c.Rounds > 8 || c.ID == "" {
		return ExplorationReport{}, fmt.Errorf("invalid exploration question or rounds")
	}
	grounded := fermatTopic(question)
	if c.Sage != nil && c.Offline {
		return ExplorationReport{}, fmt.Errorf("Sage research requires online planning")
	}
	useSage := c.Sage != nil && !grounded
	roles := map[string]string{"plan": "Decompose the question and distinguish established and open results.", "background": "Explain relevant mathematical definitions and known results; do not invent citations.", "approach": "Suggest approaches and explicitly identify gaps.", "experiment": "Suggest bounded exact positive integer power-equation examples if relevant.", "review": "Critically synthesize parent findings; identify unsupported claims and next steps."}
	nodes := policy.RoundNodes(c.Rounds, [][]string{{"plan"}, {"background", "approach", "experiment"}, {"review"}}, func(round int, role string) exploreInput { return exploreInput{Role: role, Round: round} })
	plan, err := workflow.Flow(recordcodec.RecordOptions{}, "math-temp-explore-node", "1", func(t exploreTask) Exploration { return t.Input.Result }, workflow.Transform("investigate", func(ctx context.Context, t exploreTask) (exploreTask, error) {
		ctx = c.parallelContext(ctx)
		start := time.Now()
		progress(c, "round=%d/%d node=%s role=%s model=%s started", t.Input.Round, c.Rounds, t.ID, t.Input.Role, roleModel(c, t.Input.Role))
		defer func() { progress(c, "node=%s returned after %s", t.ID, elapsed(start)) }()
		if grounded && t.Input.Role == "experiment" {
			sig := fermatSignatures[t.Input.Round-1]
			sweep, err := fermatSweep(ctx, sig[0], sig[1], sig[2], 256)
			if err != nil {
				return t, err
			}
			t.Input.Result = Exploration{Text: sweepText(sweep), Sweep: &sweep}
			progress(c, "round=%d systematic experiment pairs=%d solutions=%d primitive=%d", t.Input.Round, sweep.Pairs, sweep.Solutions, sweep.Primitive)
			return t, nil
		}
		if useSage && t.Input.Role == "experiment" {
			if len(t.Parents) != 1 {
				return t, fmt.Errorf("missing experiment plan")
			}
			req := t.Parents[0].Value.MathRequest
			if req == nil {
				t.Input.Result.Text = "No supported Sage operation proposed"
				return t, nil
			}
			progress(c, "Sage operation=%s args=%v", req.Operation, req.Args)
			receipt, err := c.Sage.Run(ctx, *req)
			if err != nil {
				return t, err
			}
			raw, _ := json.Marshal(receipt)
			t.Input.Result = Exploration{Text: "Independently checked finite computation: " + string(raw), MathEvidence: &receipt}
			return t, nil
		}
		if c.Offline {
			t.Input.Result = Exploration{Text: "Offline fixture: " + t.Input.Role}
			return t, nil
		}
		prompt := "Explore public mathematics without asserting a proof or novelty. Return JSON Text (up to 1500 characters) and optional Experiments (at most 4 objects with X,Y,Z in 1..10000 and N in 1..32 for X^N+Y^N=Z^N). No code. All prose unverified. Question: " + question + "\nTask: " + roles[t.Input.Role]
		if useSage {
			prompt += "\nUse the original topic. Return Experiments empty. Only the plan role may propose one optional Math object with Operation and Args. If no operation is relevant, omit Math. Available operations: " + sage.Catalog()
			prompt += "\nUse only operations relevant to the original question. Finite evidence is not a general proof."
		}
		if grounded {
			sig := fermatSignatures[t.Input.Round-1]
			prompt += "\nCurated facts: " + fermatFacts
			prompt += fmt.Sprintf("\nThis round covers signature (%d,%d,%d). Discuss concrete falsifiable questions about that signature; do not claim it is open without literature evidence. Experiments must be omitted or empty; the program performs the systematic bounded sweep.", sig[0], sig[1], sig[2])
			if t.Input.Role == "review" {
				prompt += "\nAudit the computed counts and samples; distinguish observations, limitations, and unverified conjectures. Do not paraphrase other agents."
			}
		}
		for _, p := range t.Parents {
			// Only executable evidence crosses node boundaries; free-text
			// hypotheses are archived but never promoted to facts.
			if p.Value.MathEvidence != nil {
				raw, _ := json.Marshal(p.Value.MathEvidence)
				prompt += "\nChecked Sage evidence: " + string(raw)
				if t.Input.Role == "review" {
					t.Input.Result.MathEvidence = p.Value.MathEvidence
				}
			}
			if p.Value.MathRequest != nil {
				raw, _ := json.Marshal(p.Value.MathRequest)
				prompt += "\nProposed experiment (not evidence): " + string(raw)
			}
			if p.Value.Sweep != nil {
				prompt += "\nComputed evidence: " + sweepText(*p.Value.Sweep)
				t.Input.Result.Sweep = p.Value.Sweep
			}
			if len(p.Value.Checks) > 0 {
				raw, _ := json.Marshal(p.Value.Checks)
				prompt += "\nFinite checks from " + p.ID + ": " + string(raw)
			}
		}
		var reply explorationReply
		var err error
		if len(routed) != 0 {
			reply, err = routed[0](ctx, roleModel(c, t.Input.Role), prompt)
		} else {
			reply, err = ask(ctx, prompt)
		}
		if err != nil {
			return t, err
		}
		if err := validateExplorationReply(reply); err != nil {
			return t, err
		}
		t.Input.Result.Text = reply.Text
		if useSage {
			if t.Input.Role == "plan" {
				t.Input.Result.MathRequest = reply.Math
			}
			return t, nil
		}
		if grounded {
			return t, nil
		} // Random model-selected points cannot substitute for systematic experiments.
		for _, e := range reply.Experiments {
			r, err := checkPower(e)
			if err != nil {
				return t, err
			}
			t.Input.Result.Checks = append(t.Input.Result.Checks, r)
		}
		return t, nil
	}))
	if err != nil {
		return ExplorationReport{}, err
	}
	version := "3-" + digest(fmt.Sprintf("%q/%q/%q/%d/%t", question, c.Model, c.Endpoint, c.Rounds, c.Offline))
	if c.PlanModel != "" || c.ReviewModel != "" {
		version = "4-" + digest(fmt.Sprintf("%s/%q/%q", version, c.PlanModel, c.ReviewModel))
	}
	if c.Provider != "" && c.Provider != "ollama" {
		version = "provider-" + digest(version+"/"+c.Provider+"/"+c.ChatTokenField)
	}
	if c.Sage != nil {
		version = "sage-" + digest(version+"/"+c.Sage.Identity())
	}
	result, err := policy.RunGraph(ctx, c.graphConfig(), policy.GraphRun[exploreInput]{Name: "math-temp-explore", Version: c.parallelVersion(version), ID: c.ID, Resume: c.Resume, Observe: graphProgress(c), Limits: dag.Limits{MaxNodes: len(nodes), MaxParallel: max(1, c.Workers)}, Nodes: nodes}, plan)
	if err != nil {
		return ExplorationReport{}, err
	}
	if len(result.Nodes) != len(nodes) {
		return ExplorationReport{}, fmt.Errorf("incomplete exploration graph")
	}
	for _, n := range result.Nodes {
		if _, ok := result.Values[n.ID]; !ok || n.Status != dag.Succeeded {
			return ExplorationReport{}, fmt.Errorf("exploration node %s: %s: %s", n.ID, n.Status, n.Error)
		}
	}
	dependencies := make(map[string][]string, len(nodes))
	for _, n := range nodes {
		dependencies[n.ID] = n.DependsOn
	}
	return ExplorationReport{"topic-research", question, "unverified", "not-assessed", c.Offline, result.GraphSnapshot, result.Values, dependencies, useSage}, nil
}
