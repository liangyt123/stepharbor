package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"stepharbor"
	"stepharbor/plugins/llm/ollama"
	searchpolicy "stepharbor/plugins/search"
	"stepharbor/src/dag"
	"stepharbor/src/search"
	"stepharbor/src/workflow"
)

// This deliberately bounded adapter never executes model-generated Lean.
// Users select a trusted theorem statement; the model chooses fixed recipes.
var proofRecipes = map[string]string{
	"ring":            "ring",
	"omega":           "omega",
	"norm_num":        "norm_num",
	"simp":            "simp",
	"exact_search":    "exact?",
	"aesop":           "aesop",
	"intro_omega":     "intros; omega",
	"intro_ring":      "intros; ring",
	"intro_simp":      "intros; simp",
	"intro_aesop":     "intros; aesop",
	"intro_exact":     "intros; exact?",
	"nlinarith":       "nlinarith",
	"linarith":        "linarith",
	"intro_nlinarith": "intros; nlinarith",
	"intro_linarith":  "intros; linarith",
}

var recipeOrder = []string{
	"ring", "omega", "norm_num", "simp", "exact_search", "aesop",
	"intro_omega", "intro_ring", "intro_simp", "intro_aesop", "intro_exact",
	"nlinarith", "linarith", "intro_nlinarith", "intro_linarith",
}

// Accept a small, declarative proposition grammar rather than arbitrary Lean
// commands. Only identifiers, numbers, parentheses and standard arithmetic/
// logic symbols are admitted. No strings, comments, macros or tactic blocks.
func validateProposition(s string) error {
	if len(s) == 0 || len(s) > 4096 {
		return fmt.Errorf("proposition must contain 1–4096 bytes")
	}
	for _, r := range s {
		if strings.ContainsRune("abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_ ():+-*/^=<>.,∀∃→∧∨¬≠≤≥ℕℤℚℝ", r) {
			continue
		}
		return fmt.Errorf("unsupported proposition character %q", r)
	}
	for _, bad := range []string{":=", "--", "/-", "-/", ".."} {
		if strings.Contains(s, bad) {
			return fmt.Errorf("unsupported proposition syntax %q", bad)
		}
	}
	// Reject command, metaprogramming, and proof-introducing tokens.
	for _, token := range strings.FieldsFunc(s, func(r rune) bool {
		return !strings.ContainsRune("abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_", r)
	}) {
		switch token {
		case "by", "sorry", "sorryAx", "admit", "axiom", "theorem", "def", "opaque", "unsafe", "import", "run_tac", "run_elab", "set_option", "let", "in", "do", "match", "macro", "elab", "syntax", "where", "have", "show", "fun", "nomatch", "if", "then", "else":
			return fmt.Errorf("unsupported proposition token %q", token)
		}
	}
	return nil
}

func readProposition(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, 4097))
	if err != nil {
		return "", err
	}
	if len(data) > 4096 {
		return "", fmt.Errorf("proposition file exceeds 4096 bytes")
	}
	s := strings.TrimSpace(string(data))
	if err := validateProposition(s); err != nil {
		return "", err
	}
	return s, nil
}

func proofSource(statement, recipe string) (string, error) {
	if err := validateProposition(statement); err != nil {
		return "", err
	}
	tactic, err := recipeTactics(recipe)
	if err != nil {
		return "", err
	}
	// No model-controlled tactics, imports, identifiers or options.
	// The kernel verifies the complete, unchanged proposition.
	return "import Mathlib\nset_option autoImplicit false\nset_option maxHeartbeats 200000\n\ntheorem research_goal : (" + statement + ") := by\n  " + tactic + "\n#print axioms research_goal\n", nil
}

type theoremAttempt struct {
	Recipe         string
	Target         string
	NodeID         string
	ContinuationOf string
	Proof          FormalProof
	Auxiliary      *AuxiliaryReceipt
}

type theoremChoice struct {
	Recipe         string
	Target         string
	ContinuationOf string
	Auxiliary      *AuxiliaryProposal
	MemoryID       string
}

type theoremState struct {
	Round       int
	Attempts    []theoremAttempt
	Status      string
	Composition *FormalProof
	Memory      []ProofMemoryEntry
	Pruning     ProofPruningStats
}

type theoremReceipt struct {
	Attempt   *theoremAttempt
	Auxiliary *AuxiliaryReceipt
}

type theoremInput = searchpolicy.IterationInput[theoremState, theoremChoice, theoremReceipt]
type theoremOutput = searchpolicy.IterationOutput[theoremState, theoremChoice, theoremReceipt]
type theoremTask = dag.Task[theoremInput, theoremOutput]
type theoremGraph = stepharbor.GraphHandle[theoremInput, theoremOutput]

type TheoremReport struct {
	Kind        string
	Statement   string
	Model       string
	Offline     bool
	ProofStatus string
	Attempts    []theoremAttempt
	GraphNodes  []DAGNodeReport
	Lemmas      []string
	Targets     []TheoremTarget
	Composition *FormalProof
	Memory      []ProofMemoryEntry
	Pruning     ProofPruningStats
}

func chooseRecipesRanked(ctx context.Context, model, statement string, previous []theoremAttempt, width int, offline bool, stats *ProofPruningStats, memory ...ProofMemoryEntry) ([]string, error) {
	available, observations := rankedAvailableRecipes(previous, offline)
	observations.PlanningCalls = 1
	observations.OfferedOptions = len(available)
	if stats != nil {
		stats.add(observations)
	}
	available = prioritizeRemembered(available, memory)
	width = min(width, len(available))
	if width == 0 {
		return nil, nil
	}
	fallback := available[:width]
	if offline {
		return fallback, nil
	}
	var diagnostics []string
	for _, a := range previous[max(0, len(previous)-4):] {
		diagnostic := []rune(a.Proof.Diagnostic)
		if len(diagnostic) > 500 {
			diagnostic = diagnostic[:500]
		}
		diagnostics = append(diagnostics, a.Recipe+": "+string(diagnostic)+"; Lean remaining goals: "+strings.Join(a.Proof.RemainingGoals, " | ")+"; local Mathlib premises: "+strings.Join(a.Proof.Premises, ", "))
	}
	payload := map[string]any{
		"model": model, "stream": false, "format": "json", "keep_alive": 0,
		"options": map[string]any{"num_ctx": 4096, "num_predict": 256},
		"prompt":  fmt.Sprintf("Select up to %d different available Lean proof paths for the exact proposition. A slash separates successive fixed actions. Paths extending earlier failed paths replay the entire prefix before applying one additional action. Use remaining goals and diagnostics to choose an extension. Return only JSON with Recipes (array of exact available path names). Do not write code or change the proposition. Proposition: %s. Available: %v. Earlier failed diagnostics: %v. Historical proof hints (not current proofs): %v.", width, statement, available, diagnostics, memory),
	}
	applyThinkingOptions(payload, model, true)
	choice, err := ollama.GenerateJSON[struct{ Recipes []string }](ctx, ollama.Config{Endpoint: ollamaURL() + "/api/generate", Timeout: 300 * time.Second, MaxResponseBytes: 1 << 20}, payload)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return fallback, nil
	}
	if len(choice.Recipes) == 0 || len(choice.Recipes) > width {
		return fallback, nil
	}
	allowed := map[string]bool{}
	for _, name := range available {
		allowed[name] = true
	}
	for _, name := range choice.Recipes {
		if !allowed[name] {
			return fallback, nil
		}
		delete(allowed, name)
	}
	return choice.Recipes, nil
}

func theoremPlanID(round int) string { return fmt.Sprintf("r%02d-plan", round) }
func theoremJoinID(round int) string { return fmt.Sprintf("r%02d-join", round) }

type theoremChecker func(context.Context, string, string) FormalProof

func theoremPlan(statement, model string, rounds, budget int, offline, synthesize bool, check theoremChecker, graph **theoremGraph) (*workflow.Plan[theoremTask, theoremOutput], error) {
	return searchpolicy.IterationPlan("theorem-node", "11", searchpolicy.Iteration[theoremState, theoremChoice, theoremReceipt]{
		Strategy: search.Strategy[*theoremState, theoremChoice, theoremReceipt]{
			Generate: func(ctx context.Context, s *theoremState, width int) ([]theoremChoice, error) {
				var choices []theoremChoice
				if synthesize && !offline && width >= 2 && len(theoremTargets(statement)) == 1 && shouldProposeAuxiliary(s.Attempts) {
					proposal, memoryID := rememberedAuxiliary(s.Memory)
					if proposal == nil {
						var err error
						proposal, err = proposeAuxiliary(ctx, model, statement, s.Attempts)
						if err != nil {
							return nil, err
						}
					}
					if proposal != nil {
						choices = append(choices, theoremChoice{Recipe: auxiliaryRecipe(*proposal), Auxiliary: proposal, MemoryID: memoryID})
						width -= 2
					}
				}
				normal, err := chooseTheoremChoicesRanked(ctx, model, statement, s.Attempts, width, offline, &s.Pruning, s.Memory...)
				return append(choices, normal...), err
			},
			Update: func(_ context.Context, s *theoremState, rows []search.Evaluation[theoremChoice, theoremReceipt]) (*theoremState, error) {
				for _, row := range rows {
					if row.Value.Attempt == nil {
						return nil, fmt.Errorf("missing proof receipt")
					}
					a := *row.Value.Attempt
					s.Attempts = append(s.Attempts, a)
					if a.Target == "" && a.Proof.Status == "proved" && !offline {
						s.Status = "proved"
					}
				}
				if !offline && readyToCompose(statement, s.Attempts) {
					return s, nil
				}
				if s.Status == "" && (proofBudgetUsed(s.Attempts) >= budget || (len(s.Attempts) > 0 && s.Round >= rounds)) {
					s.Status = "unproved"
				}
				return s, nil
			},
			Stop: func(s *theoremState) bool { return s.Status != "" },
		},
		Width: func(s *theoremState, round int) int {
			s.Round = round
			return min(3, budget-proofBudgetUsed(s.Attempts))
		},
		Empty: func(s *theoremState) { s.Status = "unproved" },
		Verify: func(ctx context.Context, t theoremTask, c theoremChoice) (theoremReceipt, error) {
			var out theoremReceipt
			switch t.Input.Role {
			case "attempt":
				if err := validateContinuation(t, c); err != nil {
					return out, err
				}
				target, err := theoremTarget(statement, c.Target)
				if err != nil {
					return out, err
				}
				source, err := proofSource(target, c.Recipe)
				if err != nil {
					return out, err
				}
				proof, err := checkedProof(ctx, source, c.Recipe, check)
				if err != nil {
					return out, err
				}
				out.Attempt = &theoremAttempt{Recipe: c.Recipe, Target: c.Target, NodeID: t.ID, ContinuationOf: c.ContinuationOf, Proof: proof}
			case "auxiliary":
				if c.Auxiliary == nil {
					return out, fmt.Errorf("missing auxiliary proposal")
				}
				proof, err := checkAuxiliary(ctx, *c.Auxiliary, !offline, check)
				if err != nil {
					return out, err
				}
				out.Auxiliary = &AuxiliaryReceipt{Proposal: *c.Auxiliary, NodeID: t.ID, Proof: proof, MemoryID: c.MemoryID}
			case "use-auxiliary":
				var receipt *AuxiliaryReceipt
				for _, parent := range t.Parents {
					if v := parent.Value.Receipt; v != nil && v.Auxiliary != nil && v.Auxiliary.NodeID == parent.ID {
						receipt = v.Auxiliary
					}
				}
				if receipt == nil || c.Auxiliary == nil || receipt.Proposal != *c.Auxiliary || receipt.MemoryID != c.MemoryID || auxiliaryRecipe(receipt.Proposal) != c.Recipe {
					return out, fmt.Errorf("invalid auxiliary dependency")
				}
				proof := FormalProof{Status: "error", Backend: "not-run", Diagnostic: "auxiliary lemma not verified", SourceSHA256: sourceDigest("")}
				if receipt.Proof.Status == "proved" && !offline {
					source, err := auxiliaryGoalSource(statement, *receipt)
					if err != nil {
						return out, err
					}
					proof, err = checkedProof(ctx, source, "use-auxiliary", check)
					if err != nil {
						return out, err
					}
				}
				out.Attempt = &theoremAttempt{Recipe: c.Recipe, NodeID: t.ID, Proof: proof, Auxiliary: receipt}
			default:
				return out, fmt.Errorf("invalid proof role")
			}
			return out, nil
		},
		Branch: func(round, i int, c theoremChoice) []dag.Node[theoremInput] {
			id, plan := fmt.Sprintf("r%02d-proof-%d", round, i+1), theoremPlanID(round)
			parents := []string{plan}
			if c.Auxiliary != nil {
				lemma := id + "-lemma"
				return []dag.Node[theoremInput]{
					{ID: lemma, Input: theoremInput{Role: "auxiliary", Round: round, Index: i}, DependsOn: parents},
					{ID: id, Input: theoremInput{Role: "use-auxiliary", Round: round, Index: i}, DependsOn: []string{plan, lemma}},
				}
			}
			if c.ContinuationOf != "" {
				parents = append(parents, c.ContinuationOf)
			}
			return []dag.Node[theoremInput]{{ID: id, Input: theoremInput{Role: "attempt", Round: round, Index: i}, DependsOn: parents}}
		},
		Final: func(round int, s *theoremState) *dag.Node[theoremInput] {
			if offline || !readyToCompose(statement, s.Attempts) {
				return nil
			}
			deps := []string{theoremJoinID(round)}
			for _, receipt := range verifiedTargets(statement, s.Attempts) {
				deps = append(deps, receipt.NodeID)
			}
			return &dag.Node[theoremInput]{ID: "compose", Input: theoremInput{Role: "final", Round: round}, DependsOn: deps}
		},
		Finish: func(ctx context.Context, t theoremTask, s *theoremState) error {
			if len(t.Parents) != 1+len(theoremTargets(statement)) {
				return fmt.Errorf("missing composition dependencies")
			}
			var receipts []*theoremAttempt
			for _, parent := range t.Parents[1:] {
				v := parent.Value.Receipt
				if v == nil || v.Attempt == nil || v.Attempt.NodeID != parent.ID {
					return fmt.Errorf("lemma receipt node mismatch")
				}
				receipts = append(receipts, v.Attempt)
			}
			source, err := compositionSource(statement, receipts...)
			if err != nil {
				return err
			}
			proof, err := checkedProof(ctx, source, "compose", check)
			if err != nil {
				return err
			}
			s.Composition, s.Status = &proof, "unproved"
			if !offline && proof.Status == "proved" {
				s.Status = "proved"
			}
			return nil
		},
	}, graph)
}

func executeTheorem(ctx context.Context, db, id, model, statement string, rounds, budget int, offline, resume bool, prover *leanProver) (TheoremReport, error) {
	if err := validateProposition(statement); err != nil {
		return TheoremReport{}, err
	}
	if rounds < 1 || rounds > 8 || budget < 1 || budget > len(recipeOrder) {
		return TheoremReport{}, fmt.Errorf("theorem mode: rounds 1–8, candidate budget 1–%d", len(recipeOrder))
	}
	if !offline && prover == nil {
		return TheoremReport{}, fmt.Errorf("theorem mode requires a prepared Lean project")
	}
	identity := "offline-fixture"
	check := func(_ context.Context, source, _ string) FormalProof {
		return FormalProof{Status: "error", Backend: "offline-fixture", Source: source, SourceSHA256: sourceDigest(source), Diagnostic: "offline fixture: Lean not executed"}
	}
	if !offline {
		identity = prover.identity
		var session *leanDiagnosticSession
		if os.Getenv("MATH_DISCOVERY_LEAN_SESSION") == "1" {
			// The execution mode affects durable receipts. Resume requires
			// the same setting, even when the advisory session falls back.
			identity += "/lsp-diagnostics-v1"
			session = startLeanDiagnosticSession(ctx, prover)
			if session != nil {
				defer session.close()
			}
		}
		check = func(ctx context.Context, source, _ string) FormalProof {
			if session != nil {
				if hint, ok := session.failedProof(ctx, source); ok {
					return hint
				}
			}
			proof := prover.runProof(ctx, source, "proved", "Mathlib", 60*time.Second)
			if proof.Status == "error" && len(proof.RemainingGoals) > 0 && ctx.Err() == nil {
				proof.Premises = prover.findPremises(ctx, source)
			}
			return proof
		}
	}
	var memory []ProofMemoryEntry
	if !offline && !resume {
		var err error
		memory, err = loadProofMemory(ctx, db, identity, statement)
		if err != nil {
			return TheoremReport{}, fmt.Errorf("load proof memory: %w", err)
		}
	}
	report, err := executeTheoremWithMemory(ctx, db, id, model, statement, rounds, budget, offline, resume, identity, check, !offline, memory)
	if err != nil || offline {
		return report, err
	}
	if err := saveProofMemory(ctx, db, identity, report); err != nil {
		return report, fmt.Errorf("proof retained; memory write failed (retry with -resume): %w", err)
	}
	return report, nil
}

// Tests can inject receipts to exercise composition orchestration without
// claiming that Lean was run. The CLI always uses the concrete checker.
func executeTheoremWithChecker(ctx context.Context, db, id, model, statement string, rounds, budget int, offline, resume bool, identity string, check theoremChecker, synthesis ...bool) (TheoremReport, error) {
	return executeTheoremWithMemory(ctx, db, id, model, statement, rounds, budget, offline, resume, identity, check, len(synthesis) > 0 && synthesis[0], nil)
}

func executeTheoremWithMemory(ctx context.Context, db, id, model, statement string, rounds, budget int, offline, resume bool, identity string, check theoremChecker, synthesize bool, memory []ProofMemoryEntry) (TheoremReport, error) {
	version := "11-" + sourceDigest(fmt.Sprintf("%q/%q/%d/%d/%t/%q/%t", statement, model, rounds, budget, offline, identity, synthesize))
	result, err := searchpolicy.RunExpandingGraph(ctx, stepharbor.Config{Storage: stepharbor.SQLite(db), Workers: 1},
		searchpolicy.GraphRun[theoremInput]{
			Name: "math-theorem", Version: version, ID: id, Resume: resume,
			Limits: dag.Limits{MaxNodes: budget + 2*rounds + 1, MaxParallel: 1},
			Nodes:  []dag.Node[theoremInput]{{ID: theoremPlanID(1), Input: theoremInput{Role: "plan", Round: 1, Seed: &theoremState{Memory: memory}}}},
		}, func(graph **theoremGraph) (*workflow.Plan[theoremTask, theoremOutput], error) {
			return theoremPlan(statement, model, rounds, budget, offline, synthesize, check, graph)
		})
	if err != nil {
		return TheoremReport{}, err
	}
	report := TheoremReport{Kind: "theorem-research", Statement: statement, Model: model, Offline: offline, Lemmas: theoremLemmas(statement), Targets: theoremTargets(statement)}
	topology, final, err := projectGraph(result, func(v theoremOutput) []string { return v.Parents }, func(_ string, v theoremOutput) bool {
		return v.State != nil && v.State.Status != ""
	})
	if err != nil {
		return TheoremReport{}, err
	}
	report.GraphNodes = topology
	report.ProofStatus, report.Attempts, report.Composition, report.Memory, report.Pruning = final.State.Status, final.State.Attempts, final.State.Composition, final.State.Memory, final.State.Pruning
	return report, nil
}
