package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"time"

	"stepharbor"
	"stepharbor/src/workflow"
)

// Candidate represents two integer polynomials, coefficients in ascending degree.
type Candidate struct {
	Left  []int64
	Right []int64
}
type State struct {
	Candidates      []Candidate
	Accepted        int
	Rejected        int
	Duplicates      int
	Invalid         int
	Round           int
	Seen            map[string]bool
	History         []RoundResult
	Evidence        []EvidenceRecord
	Decisions       []Decision
	DecisionHistory [][]Decision
	DecisionSources []string
	ResearchNodes   []ResearchNode
	ResearchParent  string
	SearchStatus    string
	Issued          int

	SharedEvidence []EvidenceRecord
	ResearchPlans  []ResearchPlan
	ActiveGoal     string
	GraphNodes     []DAGNodeReport
}
type RoundResult struct {
	Accepted, Rejected, Duplicates, Invalid int
}

func verify(c Candidate) (bool, bool) {
	if len(c.Left) == 0 || len(c.Right) == 0 || len(c.Left) > 9 || len(c.Right) > 9 {
		return false, false
	}
	for _, side := range [][]int64{c.Left, c.Right} {
		for _, v := range side {
			if v < -1000 || v > 1000 {
				return false, false
			}
		}
	}
	for i := 0; i < 9; i++ {
		var a, b int64
		if i < len(c.Left) {
			a = c.Left[i]
		}
		if i < len(c.Right) {
			b = c.Right[i]
		}
		if a != b {
			return false, true
		}
	}
	return true, true
}

// candidateKey normalizes trailing zero coefficients and symmetric equality.
func candidateKey(c Candidate) string {
	normalize := func(a []int64) string {
		for len(a) > 1 && a[len(a)-1] == 0 {
			a = a[:len(a)-1]
		}
		raw, _ := json.Marshal(a)
		return string(raw)
	}
	a, b := normalize(c.Left), normalize(c.Right)
	if a > b {
		a, b = b, a
	}
	return a + "=" + b
}

func evaluate(_ context.Context, s State) (State, error) {
	seen := s.Seen
	if seen == nil {
		seen = map[string]bool{}
	}
	s.Accepted, s.Rejected, s.Duplicates, s.Invalid = 0, 0, 0, 0
	for _, i := range evaluationOrder(s) {
		c := s.Candidates[i]
		equal, valid := verify(c)
		if !valid {
			s.Invalid++
			s.Evidence = append(s.Evidence, EvidenceRecord{Round: s.Round + 1, Status: "invalid"})
			continue
		}
		key := candidateKey(c)
		if seen[key] {
			s.Duplicates++
			s.Evidence = append(s.Evidence, EvidenceRecord{Round: s.Round + 1, Key: key, Status: "duplicate"})
			continue
		}
		seen[key] = true
		if equal {
			s.Accepted++
		} else {
			s.Rejected++
		}
		s.Evidence = append(s.Evidence, recordEvidence(s.Round+1, key, c, equal))
	}
	s.Seen = seen
	s.Round++
	s.History = append(s.History, RoundResult{s.Accepted, s.Rejected, s.Duplicates, s.Invalid})
	return s, nil
}

func generate(ctx context.Context, model string, previous State, feedback bool) (State, error) {
	request := map[string]any{"model": model, "stream": false, "format": "json", "keep_alive": 0, "options": map[string]any{"num_ctx": 2048, "num_predict": 1024}, "prompt": "Return a JSON object with Candidates, an array of at most 8 pairs of integer polynomial coefficient arrays Left and Right in ascending degree. Use degree at most 8 and coefficients between -1000 and 1000. Include both equal and unequal examples. No code."}
	requestTimeout := 90 * time.Second
	applyThinkingOptions(request, model, true)
	if isQwen35(model) || isMiniCPM5(model) {
		request["keep_alive"] = "2m"
		requestTimeout = 180 * time.Second
	}
	if isMiniCPM5(model) {
		requestTimeout = 300 * time.Second
	}
	if previous.ActiveGoal != "" {
		request["prompt"] = request["prompt"].(string) + "\nResearch target: " + goalDescription(previous.ActiveGoal) + ". Generate comparisons that exercise this target. Do not assert a proof or novelty."
	}
	if feedback {
		request["prompt"] = request["prompt"].(string) + referenceContext(previous) + branchFeedback(previous) + sharedFeedback(previous.SharedEvidence)
	}
	if feedback && len(previous.History) > 0 {
		last := previous.History[len(previous.History)-1]
		request["prompt"] = request["prompt"].(string) + fmt.Sprintf(" Previous round: accepted=%d rejected=%d duplicate=%d invalid=%d. Vary coefficients and avoid malformed arrays.", last.Accepted, last.Rejected, last.Duplicates, last.Invalid)
	}
	raw, err := json.Marshal(request)
	if err != nil {
		return State{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, ollamaURL()+"/api/generate", bytes.NewReader(raw))
	if err != nil {
		return State{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	client := &http.Client{Timeout: requestTimeout, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Do(req)
	if err != nil {
		return State{}, err
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return State{}, fmt.Errorf("ollama status %d", res.StatusCode)
	}
	var response struct{ Response string }
	if err = json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&response); err != nil {
		return State{}, err
	}
	var payload struct{ Candidates []Candidate }
	d := json.NewDecoder(strings.NewReader(response.Response))
	d.DisallowUnknownFields()
	if err = d.Decode(&payload); err != nil {
		return State{}, err
	}
	if err = d.Decode(new(any)); err != io.EOF {
		return State{}, fmt.Errorf("unexpected trailing JSON")
	}
	if len(payload.Candidates) == 0 || len(payload.Candidates) > 8 {
		return State{}, fmt.Errorf("candidate count must be 1–8")
	}
	previous.Candidates = payload.Candidates
	return previous, nil
}

func buildPlan(rounds int, model string, offline, feedback bool) (*workflow.Plan[State, State], error) {
	return buildPlanWithDecision(rounds, model, offline, feedback, "")
}

func buildPlanWithDecision(rounds int, model string, offline, feedback bool, decisionModel string) (*workflow.Plan[State, State], error) {
	if rounds < 1 || rounds > 32 {
		return nil, fmt.Errorf("rounds must be 1–32")
	}
	stages := make([]workflow.Stage[State], 0, 3*rounds)
	for i := 0; i < rounds; i++ {
		stages = append(stages,
			workflow.Transform(fmt.Sprintf("generate-%02d", i), func(ctx context.Context, s State) (State, error) {
				if offline {
					n := int64(s.Round + 1)
					s.Candidates = []Candidate{{[]int64{1, 2}, []int64{1, 2, 0}}, {[]int64{n}, []int64{n + 1}}}
					return s, nil
				}
				return generate(ctx, model, s, feedback)
			}),
			workflow.Transform(fmt.Sprintf("decide-%02d", i), func(ctx context.Context, s State) (State, error) {
				return decideWithModel(ctx, s, decisionModel, offline, ollamaURL()+"/api/generate")
			}),
			workflow.Transform(fmt.Sprintf("verify-%02d", i), evaluate),
		)
	}
	version := fmt.Sprintf("8-%x", sha256.Sum256([]byte(fmt.Sprintf("%d/%t/%t/%q/%q", rounds, offline, feedback, model, decisionModel))))
	return workflow.Flow("math-discovery", version, func(s State) State { return s }, stages...)
}

func run() error {
	model := flag.String("model", configuredModel(), "local Ollama model")
	decisionModel := flag.String("decision-model", "", "candidate-ranking model; omitted reuses model, explicit empty uses rules")
	db := flag.String("db", "math-discovery.db", "SQLite checkpoint database")
	id := flag.String("id", "math-demo-002", "durable workflow ID; use a new ID for a new run")
	offline := flag.Bool("offline", false, "use deterministic fixture without Ollama")
	feedback := flag.Bool("feedback", true, "include previous round counts in model prompt")
	rounds := flag.Int("rounds", 3, "number of research rounds (1–32)")
	timeout := flag.Duration("timeout", 10*time.Minute, "wall-clock deadline")
	resume := flag.Bool("resume", false, "await an existing run with identical configuration")
	adaptive := flag.Bool("adaptive", false, "run bounded durable DAG research")
	legacySearch := flag.Bool("legacy-search", false, "use previous BindSearch implementation for old run IDs")
	shared := flag.Bool("shared-memory", false, "retrieve and publish verified examples using local Qdrant and Ollama")
	leanProject := flag.String("lean-project", "", "optional prepared Lean/Mathlib project for adaptive formal verification")
	leanSearch := flag.Bool("lean-search", false, "try LeanCopilot/ReProver proof search before deterministic proof")
	maxCandidates := flag.Int("max-candidates", 32, "adaptive search evaluation budget (1–256)")
	goals := flag.Bool("research-goals", false, "enable bounded polynomial coverage goals and early convergence")
	jev := flag.Bool("jev", false, "use local JevAny typed decisions for adaptive research goals")
	topic := flag.String("topic", "", "user-supplied public mathematical question; exploratory DAG mode")
	theoremFile := flag.String("theorem-file", "", "trusted single-line Lean proposition, not a Lean program")
	formalizeTopic := flag.String("formalize-topic", "", "propose a Lean proposition for human review; never execute it")
	discoverTopic := flag.String("discover-topic", "", "bounded autonomous arithmetic conjecture research")
	flag.Parse()
	decisionExplicit := false
	flag.Visit(func(f *flag.Flag) {
		if f.Name == "decision-model" {
			decisionExplicit = true
		}
	})
	if !decisionExplicit {
		*decisionModel = *model
	}
	if *timeout <= 0 {
		return fmt.Errorf("timeout must be positive")
	}
	parent, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	ctx, cancel := context.WithTimeout(parent, *timeout)
	defer cancel()
	if *discoverTopic != "" {
		if *formalizeTopic != "" || *theoremFile != "" || *topic != "" || *shared || *leanSearch || *jev || *legacySearch || *goals {
			return fmt.Errorf("discover-topic is a separate research mode")
		}
		var prover *leanProver
		if !*offline {
			if *leanProject == "" {
				return fmt.Errorf("discover-topic requires a prepared Lean project")
			}
			var err error
			prover, err = openLeanProver(*leanProject)
			if err != nil {
				return err
			}
		}
		report, err := executeDiscovery(ctx, *db, *id, *model, strings.TrimSpace(*discoverTopic), *rounds, *offline, *resume, prover)
		if err != nil {
			return err
		}
		return json.NewEncoder(os.Stdout).Encode(report)
	}
	if *formalizeTopic != "" {
		if *theoremFile != "" || *topic != "" || *offline || *resume || *shared || *leanProject != "" || *leanSearch || *jev || *legacySearch || *goals {
			return fmt.Errorf("formalize-topic is an independent, nonexecuting proposal mode")
		}
		r, err := formalizeQuestion(ctx, *model, strings.TrimSpace(*formalizeTopic))
		if err != nil {
			return err
		}
		return json.NewEncoder(os.Stdout).Encode(r)
	}
	if *theoremFile != "" {
		if *topic != "" || *shared || *leanSearch || *jev || *legacySearch || *goals {
			return fmt.Errorf("theorem-file is a separate proof mode")
		}
		statement, err := readProposition(*theoremFile)
		if err != nil {
			return err
		}
		var prover *leanProver
		if !*offline {
			if *leanProject == "" {
				return fmt.Errorf("theorem-file requires lean-project")
			}
			prover, err = openLeanProver(*leanProject)
			if err != nil {
				return err
			}
		}
		r, err := executeTheorem(ctx, *db, *id, *model, statement, *rounds, min(*maxCandidates, len(recipeOrder)), *offline, *resume, prover)
		if err != nil {
			return err
		}
		return json.NewEncoder(os.Stdout).Encode(r)
	}
	if strings.TrimSpace(*topic) != "" {
		if *shared || *leanProject != "" || *leanSearch || *jev || *legacySearch || *goals {
			return fmt.Errorf("topic mode uses its own exploratory DAG; benchmark-only memory, Lean and goal flags are unsupported")
		}
		r, err := executeTopic(ctx, *db, *id, *model, strings.TrimSpace(*topic), *rounds, *offline, *resume)
		if err != nil {
			return err
		}
		return json.NewEncoder(os.Stdout).Encode(r)
	}
	if *shared && (!*adaptive || *offline || !*feedback) {
		return fmt.Errorf("shared-memory requires online adaptive mode with feedback")
	}
	if *leanSearch && *leanProject == "" {
		return fmt.Errorf("lean-search requires a prepared LeanCopilot project via lean-project")
	}
	if *legacySearch && !*adaptive {
		return fmt.Errorf("legacy-search requires adaptive mode")
	}
	if (*goals || *jev) && !*adaptive {
		return fmt.Errorf("research-goals and jev require adaptive mode")
	}
	if *jev && *offline {
		return fmt.Errorf("jev requires online mode")
	}
	var prover *leanProver
	if *leanProject != "" {
		if !*adaptive {
			return fmt.Errorf("lean-project requires adaptive mode")
		}
		var err error
		prover, err = openLeanProver(*leanProject)
		if err != nil {
			return err
		}
		if *leanSearch {
			if err := prover.enableSearch(); err != nil {
				return err
			}
		}
	}
	if *adaptive {
		memory := localResearchMemory()
		var seed []EvidenceRecord
		if *shared && !*resume {
			var err error
			seed, err = memory.retrieve(ctx)
			if err != nil {
				return fmt.Errorf("shared memory retrieval: %w", err)
			}
		}
		execute := executeResearchDAG
		if *legacySearch {
			execute = executeAdaptiveConfigured
		}
		result, err := execute(ctx, *db, *id, *resume, *rounds, *maxCandidates, *model, *decisionModel, *offline, *feedback, prover, goalPolicy{enabled: *goals || *jev, jev: *jev}, seed...)
		if err != nil {
			return err
		}
		report := summarize(result, *model, *offline, *feedback)
		if *shared {
			report.MemoryPublished, err = memory.publish(ctx, result.Evidence)
			if err != nil {
				return fmt.Errorf("research result retained; memory publication failed (retry with -resume): %w", err)
			}
		}
		return json.NewEncoder(os.Stdout).Encode(report)
	}
	plan, err := buildPlanWithDecision(*rounds, *model, *offline, *feedback, *decisionModel)
	if err != nil {
		return err
	}
	result, err := execute(ctx, *db, plan, *id, *resume)
	if err != nil {
		return err
	}
	return json.NewEncoder(os.Stdout).Encode(summarize(result, *model, *offline, *feedback))
}

// execute uses the existing durable handle rather than resubmitting on resume.
func execute(ctx context.Context, db string, plan *workflow.Plan[State, State], id string, resume bool) (State, error) {
	app, err := stepharbor.Open(ctx, stepharbor.Config{Storage: stepharbor.SQLite(db), Workers: 1})
	if err != nil {
		return State{}, err
	}
	defer app.Close()
	handle, err := stepharbor.Bind(app, plan)
	if err != nil {
		return State{}, err
	}
	if err := app.Start(ctx); err != nil {
		return State{}, err
	}
	if !resume {
		if err := handle.Submit(ctx, id, State{}); err != nil {
			return State{}, err
		}
	}
	return handle.Await(ctx, id)
}

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}
