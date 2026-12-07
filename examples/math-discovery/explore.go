package main

import (
	"context"
	"encoding/json"
	"fmt"
	"math/big"
	"strings"
	"time"
	"unicode/utf8"

	policy "stepharbor/plugins/search"
	"stepharbor/src/dag"
	"stepharbor/src/workflow"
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
}
type Exploration struct {
	Text   string
	Checks []PowerCheck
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
}

func validateExplorationReply(reply explorationReply) error {
	if strings.TrimSpace(reply.Text) == "" || !utf8.ValidString(reply.Text) || utf8.RuneCountInString(reply.Text) > 1500 || len(reply.Experiments) > 4 {
		return fmt.Errorf("invalid exploration reply: expected nonempty Text up to 1500 characters and at most 4 Experiments")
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
	roles := map[string]string{"plan": "Decompose the question and distinguish established and open results.", "background": "Explain relevant mathematical definitions and known results; do not invent citations.", "approach": "Suggest approaches and explicitly identify gaps.", "experiment": "Suggest bounded exact positive integer power-equation examples if relevant.", "review": "Critically synthesize parent findings; identify unsupported claims and next steps."}
	nodes := policy.RoundNodes(c.Rounds, [][]string{{"plan"}, {"background", "approach", "experiment"}, {"review"}}, func(round int, role string) exploreInput { return exploreInput{Role: role, Round: round} })
	plan, err := workflow.Flow("math-temp-explore-node", "1", func(t exploreTask) Exploration { return t.Input.Result }, workflow.Transform("investigate", func(ctx context.Context, t exploreTask) (exploreTask, error) {
		ctx = c.parallelContext(ctx)
		start := time.Now()
		progress(c, "round=%d/%d node=%s role=%s model=%s started", t.Input.Round, c.Rounds, t.ID, t.Input.Role, roleModel(c, t.Input.Role))
		defer func() { progress(c, "node=%s returned after %s", t.ID, elapsed(start)) }()
		if c.Offline {
			t.Input.Result = Exploration{Text: "Offline fixture: " + t.Input.Role}
			return t, nil
		}
		prompt := "Explore public mathematics without asserting a proof or novelty. Return JSON Text (up to 1500 characters) and optional Experiments (at most 4 objects with X,Y,Z in 1..10000 and N in 1..32 for X^N+Y^N=Z^N). No code. All prose unverified. Question: " + question + "\nTask: " + roles[t.Input.Role]
		for _, p := range t.Parents {
			r := []rune(p.Value.Text)
			raw, _ := json.Marshal(p.Value.Checks)
			prompt += "\nParent " + p.ID + ": " + string(r[:min(len(r), 800)]) + "\nFinite checks: " + string(raw)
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
	version := "1-" + digest(fmt.Sprintf("%q/%q/%q/%d/%t", question, c.Model, c.Endpoint, c.Rounds, c.Offline))
	if c.PlanModel != "" || c.ReviewModel != "" {
		version = "2-" + digest(fmt.Sprintf("%s/%q/%q", version, c.PlanModel, c.ReviewModel))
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
	return ExplorationReport{"topic-research", question, "unverified", "not-assessed", c.Offline, result.GraphSnapshot, result.Values, dependencies}, nil
}
