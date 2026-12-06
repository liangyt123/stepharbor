package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"stepharbor"
	"stepharbor/src/dag"
	"stepharbor/src/workflow"
)

// Topic mode explores a user question without equating LLM prose with proof.
// A tiny typed arithmetic evaluator is the only executable experiment.
type PowerExperiment struct {
	X int64
	Y int64
	Z int64
	N int
}

type PowerCheck struct {
	Input PowerExperiment
	Equal bool
}

func checkPower(e PowerExperiment) (PowerCheck, error) {
	if e.X < 1 || e.X > 10000 || e.Y < 1 || e.Y > 10000 || e.Z < 1 || e.Z > 10000 || e.N < 1 || e.N > 32 {
		return PowerCheck{}, fmt.Errorf("power experiment outside positive integer bounds")
	}
	power := func(x int64) *big.Int {
		return new(big.Int).Exp(big.NewInt(x), big.NewInt(int64(e.N)), nil)
	}
	return PowerCheck{Input: e, Equal: new(big.Int).Add(power(e.X), power(e.Y)).Cmp(power(e.Z)) == 0}, nil
}

type topicInput struct {
	Topic string
	Role  string
	Round int
}

type topicOutput struct {
	Text   string
	Checks []PowerCheck
}

type topicTask = dag.Task[topicInput, topicOutput]

type TopicNode struct {
	ID        string
	Role      string
	Round     int
	DependsOn []string
	Output    topicOutput
}

type TopicReport struct {
	Kind              string
	Topic             string
	Model             string
	Offline           bool
	Rounds            int
	ProofStatus       string
	Nodes             []TopicNode
}

func topicNodes(topic string, rounds int) []dag.Node[topicInput] {
	var nodes []dag.Node[topicInput]
	var prev []string
	for r := 1; r <= rounds; r++ {
		prefix := fmt.Sprintf("r%02d-", r)
		plan := prefix + "plan"
		nodes = append(nodes, dag.Node[topicInput]{ID: plan, Input: topicInput{topic, "plan", r}, DependsOn: prev})
		deps := []string{plan}
		for _, role := range []string{"background", "approach", "experiment"} {
			id := prefix + role
			nodes = append(nodes, dag.Node[topicInput]{ID: id, Input: topicInput{topic, role, r}, DependsOn: []string{plan}})
			deps = append(deps, id)
		}
		review := prefix + "review"
		nodes = append(nodes, dag.Node[topicInput]{ID: review, Input: topicInput{topic, "review", r}, DependsOn: deps})
		prev = []string{review}
	}
	return nodes
}

func topicPrompt(t topicTask) string {
	instructions := map[string]string{
		"plan":       "Decompose the question into tractable subquestions; distinguish known results from open questions.",
		"background": "Explain relevant definitions and known results, noting uncertainty and references that require checking.",
		"approach":   "Propose plausible mathematical approaches or lemmas, identifying gaps rather than asserting proof.",
		"experiment": "Propose bounded examples or counterexample checks. For a relevant positive-integer power equation, provide optional typed PowerExperiment examples.",
		"review":     "Critically synthesize the parent outputs, identify unsupported claims and propose next steps. Finite checks are not universal proofs.",
	}
	prompt := "Study the following public mathematics question. Do not assert a new proof, invent citations or provide executable code. Return only a JSON object with Text (a concise explanation, up to 1500 characters) and Experiments (optional array, at most 4 objects with integer X,Y,Z in 1..10000 and N in 1..32, representing X^N+Y^N=Z^N; omit if irrelevant). All prose is unverified.\nQuestion: " + t.Input.Topic + "\nRole: " + instructions[t.Input.Role]
	for _, p := range t.Parents {
		text := []rune(p.Value.Text)
		if len(text) > 800 {
			text = text[:800]
		}
		data, _ := json.Marshal(p.Value.Checks)
		prompt += "\nParent " + p.ID + " (unverified prose): " + string(text) + "\nExact finite checks: " + string(data)
	}
	return prompt
}

func topicInference(ctx context.Context, model string, t topicTask, offline bool) (topicOutput, error) {
	if offline {
		return topicOutput{Text: "Offline fixture: " + t.Input.Role + " (not a mathematical finding)"}, nil
	}
	request := map[string]any{"model": model, "stream": false, "format": "json", "keep_alive": 0, "prompt": topicPrompt(t), "options": map[string]any{"num_ctx": 8192, "num_predict": 2048}}
	applyThinkingOptions(request, model, true)
	raw, err := json.Marshal(request)
	if err != nil {
		return topicOutput{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, ollamaURL()+"/api/generate", bytes.NewReader(raw))
	if err != nil {
		return topicOutput{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	client := &http.Client{Timeout: 300 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Do(req)
	if err != nil {
		return topicOutput{}, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return topicOutput{}, fmt.Errorf("topic inference: Ollama status %d", res.StatusCode)
	}
	var response struct{ Response string }
	if err := json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&response); err != nil {
		return topicOutput{}, err
	}
	var payload struct {
		Text        string
		Experiments []PowerExperiment
	}
	decoder := json.NewDecoder(strings.NewReader(response.Response))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&payload); err != nil {
		return topicOutput{}, err
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return topicOutput{}, fmt.Errorf("unexpected trailing topic JSON")
	}
	if strings.TrimSpace(payload.Text) == "" || utf8.RuneCountInString(payload.Text) > 1500 || len(payload.Experiments) > 4 {
		return topicOutput{}, fmt.Errorf("topic output exceeds bounds or is empty")
	}
	out := topicOutput{Text: payload.Text}
	for _, e := range payload.Experiments {
		check, err := checkPower(e)
		if err != nil {
			return topicOutput{}, err
		}
		out.Checks = append(out.Checks, check)
	}
	return out, nil
}

func executeTopic(ctx context.Context, db, id, model, topic string, rounds int, offline, resume bool) (TopicReport, error) {
	if strings.TrimSpace(topic) == "" || utf8.RuneCountInString(topic) > 1000 || rounds < 1 || rounds > 8 {
		return TopicReport{}, fmt.Errorf("topic must contain 1–1000 characters, rounds 1–8")
	}
	app, err := stepharbor.Open(ctx, stepharbor.Config{Storage: stepharbor.SQLite(db), Workers: 1})
	if err != nil {
		return TopicReport{}, err
	}
	defer app.Close()
	type input struct {
		Question topicInput
		Output   topicOutput
	}
	type task = dag.Task[input, topicOutput]
	plan, err := workflow.Flow("topic-node", "1", func(t task) topicOutput { return t.Input.Output },
		workflow.Transform("investigate", func(ctx context.Context, t task) (task, error) {
			out, err := topicInference(ctx, model, topicTask{ID: t.ID, GraphID: t.GraphID, Input: t.Input.Question, Parents: t.Parents}, offline)
			t.Input.Output = out
			return t, err
		}))
	if err != nil {
		return TopicReport{}, err
	}
	version := fmt.Sprintf("1-%x", sha256.Sum256([]byte(fmt.Sprintf("%q/%q/%d/%t", topic, model, rounds, offline))))
	graph, err := stepharbor.BindDAG(app, "math-topic", version, dag.Limits{MaxNodes: 5 * rounds, MaxParallel: 1}, plan)
	if err != nil {
		return TopicReport{}, err
	}
	if err := app.Start(ctx); err != nil {
		return TopicReport{}, err
	}
	specs := topicNodes(topic, rounds)
	nodes := make([]dag.Node[input], 0, len(specs))
	for _, n := range specs {
		nodes = append(nodes, dag.Node[input]{ID: n.ID, Input: input{Question: n.Input}, DependsOn: n.DependsOn})
	}
	if !resume {
		if err := graph.Submit(ctx, id, nodes); err != nil {
			return TopicReport{}, err
		}
	}
	result, err := graph.Await(ctx, id)
	if err != nil {
		return TopicReport{}, err
	}
	report := TopicReport{Kind: "topic-research", Topic: topic, Model: model, Offline: offline, Rounds: rounds, ProofStatus: "unverified"}
	for i, n := range result.Nodes {
		if n.Status != dag.Succeeded || i >= len(specs) || n.ID != specs[i].ID {
			return TopicReport{}, fmt.Errorf("topic node %s %s: %s", n.ID, n.Status, n.Error)
		}
		spec := specs[i]
		report.Nodes = append(report.Nodes, TopicNode{ID: n.ID, Role: spec.Input.Role, Round: spec.Input.Round, DependsOn: spec.DependsOn, Output: result.Values[n.ID]})
	}
	if len(report.Nodes) != len(specs) {
		return TopicReport{}, fmt.Errorf("topic graph incomplete")
	}
	return report, nil
}
