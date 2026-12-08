package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/liangyt123/stepharbor/plugins/cache"
	"github.com/liangyt123/stepharbor/plugins/lean"
	"github.com/liangyt123/stepharbor/plugins/llm"
	"github.com/liangyt123/stepharbor/plugins/sage"
)

func main() {
	if err := cli(); err != nil {
		log.Fatal(err)
	}
}
func cli() error {
	var c Config
	serveMath := flag.Bool("serve-math", false, "serve registered math capabilities for existing MCP bridge")
	mathMaxNodes := flag.Int("math-max-nodes", 24, "operator-set MCP research graph node cap (1..128)")
	computeOnly := flag.Bool("math-compute-only", false, "serve Sage computations without a Lean project")
	listen := flag.String("listen", "127.0.0.1:8787", "loopback math service address")
	flag.StringVar(&c.Provider, "provider", "ollama", "ollama or openai-compatible")
	flag.StringVar(&c.ChatTokenField, "chat-token-field", "max_tokens", "max_tokens or max_completion_tokens for compatible APIs")
	mathTools := flag.Bool("math-tools", false, "print the bounded math operation catalog without installing Sage")
	flag.StringVar(&c.DB, "db", "math-discovery-v5.db", "SQLite database")
	flag.StringVar(&c.ID, "id", "math-001", "run ID")
	flag.StringVar(&c.Model, "model", "openbmb/minicpm5-2b", "installed local model")
	flag.StringVar(&c.PlanModel, "plan-model", "", "optional exploration planning model")
	flag.StringVar(&c.ReviewModel, "review-model", "", "optional exploration review model")
	flag.BoolVar(&c.Progress, "progress", true, "show live progress on stderr")
	flag.StringVar(&c.Endpoint, "endpoint", "http://127.0.0.1:11434/api/generate", "local Ollama generate endpoint")
	flag.StringVar(&c.Topic, "topic", "", "public arithmetic discovery topic")
	flag.StringVar(&c.Benchmark, "benchmark", "", "fixed or coverage polynomial benchmark")
	flag.BoolVar(&c.Rank, "rank", false, "rank candidates using the same installed model")
	flag.StringVar(&c.JevURL, "jev-url", "", "optional local JevAny base URL for coverage decisions")
	flag.StringVar(&c.VectorURL, "vector-url", "", "optional prepared Qdrant URL; existing nomic-embed-text required")
	flag.BoolVar(&c.Copilot, "lean-copilot", false, "optional prepared LeanCopilot proof search")
	flag.BoolVar(&c.PolynomialLean, "polynomial-lean", false, "optionally certify exact polynomial comparisons with Lean")
	useSage := flag.Bool("sage", false, "use installed SageMath for bounded exploration experiments")
	exploreTopic := flag.String("explore-topic", "", "exploratory research; no proof claims")
	agentTopic := flag.String("agent-topic", "", "local Harness research over an existing math service")
	agentService := flag.String("agent-service", "http://127.0.0.1:8787", "existing loopback math service")
	agentTurns := flag.Int("agent-turns", 6, "Harness logical turns (1..8)")
	flag.IntVar(&c.Workers, "workers", 3, "parallel DAG workers (1..16)")
	flag.IntVar(&c.GPUParallel, "gpu-parallel", 1, "shared Ollama/embedding/Copilot concurrency (1..8)")
	flag.IntVar(&c.LeanParallel, "lean-parallel", 2, "concurrent Lean checks including session (1..8)")
	flag.IntVar(&c.Rounds, "rounds", 3, "rounds")
	flag.IntVar(&c.Budget, "budget", 9, "candidate budget")
	flag.BoolVar(&c.Offline, "offline", false, "fixture; never certifies proof")
	flag.BoolVar(&c.Session, "lean-session", false, "optional Lean diagnostic session")
	draft := flag.String("formalize-topic", "", "draft a proposition for human review only")
	flag.BoolVar(&c.Resume, "resume", false, "resume existing run")
	file := flag.String("theorem-file", "", "human-reviewed single Lean proposition")
	projectPath := flag.String("lean-project", "examples/math-discovery/lean", "prepared Mathlib project")
	timeout := flag.Duration("timeout", 60*time.Minute, "run deadline")
	flag.Parse()
	c.APIKey = os.Getenv("STEPHARBOR_LLM_API_KEY")
	if *mathTools {
		fmt.Println(sage.Catalog())
		return nil
	}
	if *computeOnly && !*serveMath {
		return fmt.Errorf("math-compute-only requires serve-math")
	}
	if !*serveMath {
		if c.Provider != "ollama" && c.Provider != "openai-compatible" {
			return fmt.Errorf("unknown LLM provider")
		}
		if c.Provider == "openai-compatible" && !c.Offline {
			if c.VectorURL != "" {
				return fmt.Errorf("cloud reasoning with local embedding memory requires separate configuration; not yet supported")
			}
			if err := (llm.ChatConfig{Endpoint: c.Endpoint, APIKey: c.APIKey, Model: c.Model, TokenLimitField: c.ChatTokenField}).Validate(); err != nil {
				return err
			}
		}
	}
	if c.Workers < 1 || c.GPUParallel < 1 || c.LeanParallel < 1 {
		return fmt.Errorf("parallel limits must be positive")
	}
	if err := c.prepareParallel(); err != nil {
		return err
	}
	progress(c, "resource limits workers=%d gpu=%d lean=%d jev=1", c.Workers, c.GPUParallel, c.LeanParallel)
	if *exploreTopic == "" && (c.PlanModel != "" || c.ReviewModel != "") {
		return fmt.Errorf("role models require explore mode")
	}
	progress(c, "starting run model=%s rounds=%d budget=%d resume=%t", c.Model, c.Rounds, c.Budget, c.Resume)
	if *file != "" {
		f, err := os.Open(*file)
		if err != nil {
			return err
		}
		defer f.Close()
		raw, err := io.ReadAll(io.LimitReader(f, 4097))
		if err != nil {
			return err
		}
		if len(raw) > 4096 {
			return fmt.Errorf("theorem too long")
		}
		c.Statement = strings.TrimSpace(string(raw))
	}
	if *serveMath {
		if *agentTopic != "" || *draft != "" || *exploreTopic != "" || c.Topic != "" || c.Benchmark != "" || c.Offline || c.Resume || c.VectorURL != "" || c.JevURL != "" {
			return fmt.Errorf("serve-math is a separate tool mode")
		}
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		return serveMathCapabilities(ctx, c, *listen, *projectPath, *useSage, *computeOnly, *mathMaxNodes, os.Getenv("STEPHARBOR_TOKEN"))
	}
	ctx, cancel := context.WithTimeout(context.Background(), *timeout)
	defer cancel()
	ctx = c.parallelContext(ctx)
	if *agentTopic != "" {
		if *draft != "" || *exploreTopic != "" || *file != "" || c.Topic != "" || c.Benchmark != "" || c.Offline || c.Session || c.Rank || c.PolynomialLean || c.Copilot || c.JevURL != "" || c.VectorURL != "" || *useSage {
			return fmt.Errorf("agent mode uses the existing math service, not another local backend or research mode")
		}
		if c.DB == "math-discovery-v5.db" {
			c.DB = "math-agent-v1.db"
		}
		result, err := runMathAgent(ctx, c, *agentTopic, *agentService, os.Getenv("STEPHARBOR_TOKEN"), *agentTurns)
		if err != nil {
			return err
		}
		return json.NewEncoder(os.Stdout).Encode(map[string]any{"Kind": "harness-research", "ProofStatus": "unverified", "Result": result})
	}
	if *useSage {
		if *exploreTopic == "" || c.Offline {
			return fmt.Errorf("Sage requires online explore mode")
		}
		var err error
		c.Sage, err = sage.Open(ctx, "sage")
		if err != nil {
			return err
		}
	}
	if *draft != "" || *exploreTopic != "" {
		if (*draft != "" && *exploreTopic != "") || c.Benchmark != "" || c.Topic != "" || *file != "" || c.PolynomialLean || c.Session || c.Rank || c.JevURL != "" || c.VectorURL != "" || c.Copilot {
			return fmt.Errorf("choose exactly one research mode")
		}
		if *exploreTopic != "" {
			r, err := explore(ctx, c, *exploreTopic, nil, func(ctx context.Context, model, prompt string) (explorationReply, error) {
				selected := c
				selected.Model = model
				return modelJSON[explorationReply](ctx, selected, prompt, validateExplorationReply)
			})
			if err != nil {
				return err
			}
			return json.NewEncoder(os.Stdout).Encode(r)
		}

		if c.Offline || c.Resume || c.Topic != "" || c.Statement != "" || *file != "" {
			return fmt.Errorf("formalization is a separate online draft mode")
		}
		r, err := formalize(ctx, c, *draft)
		if err != nil {
			return err
		}
		return json.NewEncoder(os.Stdout).Encode(r)
	}
	if c.Copilot {
		if c.Offline || (c.Benchmark == "" && c.Topic == "" && c.Statement == "") {
			return fmt.Errorf("LeanCopilot requires online benchmark, discovery or proof")
		}
		if c.Benchmark != "" {
			c.PolynomialLean = true
		}
	}
	if c.PolynomialLean && c.Benchmark == "" {
		return fmt.Errorf("polynomial-lean requires benchmark mode")
	}
	var project *lean.Project
	var sessions *cache.Reader[struct{}, *lean.Session]
	identity := "offline"
	if c.Benchmark != "" && !c.Offline {
		identity = "exact-polynomial"
	}
	if !c.Offline && (c.Benchmark == "" || c.PolynomialLean) {
		var err error
		project, err = lean.OpenProject(*projectPath)
		if err != nil {
			return err
		}
		identity = project.Identity
		if c.Copilot {
			if err := validateCopilotProject(project); err != nil {
				return err
			}
		}
		if c.Session {
			var closeSessions func()
			sessions, closeSessions = startWarmLeanSession(ctx, c, project)
			defer closeSessions()
		}
	}
	check := verify(project, c.Offline, sessions)
	if c.Copilot && c.Topic != "" {
		check = discoveryCopilot(c, project, check)
	} else if c.Copilot && c.Benchmark != "" {
		check = func(ctx context.Context, candidate Candidate) (Receipt, error) {
			if candidate.Polynomial == nil {
				return Receipt{}, fmt.Errorf("Copilot requires polynomial candidate")
			}
			return verifyPolynomial(ctx, *candidate.Polynomial, project, false, true)
		}
	}
	result, err := run(ctx, c, identity, modelProposer(c), check)
	if err != nil {
		return err
	}
	state, err := final(result)
	if err != nil {
		return err
	}
	if c.VectorURL != "" {
		var err error
		if c.Topic != "" {
			_, err = arithmeticMemory(ctx, c, state.Findings, true)
		} else {
			_, err = vectorMemory(ctx, c, state.Findings, true)
		}
		if err != nil {
			return err
		}
	}
	if !c.Offline && c.Benchmark == "" {
		if err := saveHints(ctx, c.DB, identity, state); err != nil {
			return err
		}
	}
	// Search termination and proof status are deliberately separate. A finite
	// search exhausted without a proof is not a disproof or novelty claim.
	proofStatus := "unverified"
	if c.Statement != "" {
		switch state.Status {
		case "proved", "refuted":
			proofStatus = state.Status
		default:
			proofStatus = "unknown"
		}
	}
	kind := "theorem-research"
	if c.Topic != "" {
		kind = "autonomous-discovery"
	} else if c.Benchmark != "" {
		kind = "polynomial-benchmark"
	}
	dependencies := make(map[string][]string, len(result.Values))
	for id, v := range result.Values {
		dependencies[id] = v.Parents
	}
	var missing []string
	if c.Benchmark == "coverage" {
		missing = missingCoverage(&state)
	}
	return json.NewEncoder(os.Stdout).Encode(struct {
		State                  State
		Kind, Topic, Statement string
		Dependencies           map[string][]string
		Benchmark              string
		MissingCoverage        []string
		ProofStatus, Novelty   string
		Offline                bool
		Graph                  any
	}{state, kind, c.Topic, c.Statement, dependencies, c.Benchmark, missing, proofStatus, "not-assessed", c.Offline, result.GraphSnapshot})
}
