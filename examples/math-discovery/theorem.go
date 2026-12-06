package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"stepharbor"
	"stepharbor/src/dag"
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

type theoremOutput struct {
	Choices     []theoremChoice
	Attempt     *theoremAttempt
	Attempts    []theoremAttempt
	Status      string
	Parents     []string
	Composition *FormalProof
	Auxiliary   *AuxiliaryReceipt
	Memory      []ProofMemoryEntry
	Pruning     ProofPruningStats
}

type theoremInput struct {
	Role           string
	Round          int
	Recipe         string
	Target         string
	ContinuationOf string
	Result         theoremOutput
	Auxiliary      *AuxiliaryProposal
	Memory         []ProofMemoryEntry
	MemoryID       string
}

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

func chooseRecipes(ctx context.Context, model, statement string, previous []theoremAttempt, width int, offline bool, memory ...ProofMemoryEntry) ([]string, error) {
	return chooseRecipesRanked(ctx, model, statement, previous, width, offline, nil, memory...)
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
	raw, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, ollamaURL()+"/api/generate", bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	client := &http.Client{Timeout: 300 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return fallback, nil
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return fallback, nil
	}
	var response struct{ Response string }
	if err := json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&response); err != nil {
		return fallback, nil
	}
	var choice struct{ Recipes []string }
	d := json.NewDecoder(strings.NewReader(response.Response))
	d.DisallowUnknownFields()
	if d.Decode(&choice) != nil || d.Decode(new(any)) != io.EOF || len(choice.Recipes) == 0 || len(choice.Recipes) > width {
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

func appendTheorem(ctx context.Context, graph *theoremGraph, id string, nodes []dag.Node[theoremInput]) error {
	snapshot, err := graph.Snapshot(ctx, id)
	if err != nil {
		return err
	}
	present := map[string]bool{}
	for _, n := range snapshot.Nodes {
		present[n.ID] = true
	}
	count := 0
	for _, n := range nodes {
		if present[n.ID] {
			count++
		}
	}
	if count == len(nodes) {
		return nil
	}
	if count != 0 {
		return fmt.Errorf("partial theorem expansion")
	}
	return graph.Append(ctx, id, nodes)
}

type theoremChecker func(context.Context, string, string) FormalProof

func theoremPlan(statement, model string, rounds, budget int, offline, synthesize bool, check theoremChecker, graph **theoremGraph) (*workflow.Plan[theoremTask, theoremOutput], error) {
	return workflow.Flow("theorem-node", "10", func(t theoremTask) theoremOutput { return t.Input.Result },
		workflow.Transform("investigate", func(ctx context.Context, t theoremTask) (theoremTask, error) {
			out := theoremOutput{}
			for _, parent := range t.Parents {
				out.Parents = append(out.Parents, parent.ID)
			}
			switch t.Input.Role {
			case "plan":
				out.Memory = t.Input.Memory
				if len(t.Parents) > 0 {
					out.Attempts = t.Parents[0].Value.Attempts
					out.Memory = t.Parents[0].Value.Memory
				}
				width := min(3, budget-proofBudgetUsed(out.Attempts))
				if synthesize && !offline && width >= 2 && len(theoremTargets(statement)) == 1 && shouldProposeAuxiliary(out.Attempts) {
					proposal, memoryID := rememberedAuxiliary(out.Memory)
					if proposal == nil {
						var err error
						proposal, err = proposeAuxiliary(ctx, model, statement, out.Attempts)
						if err != nil {
							return t, err
						}
					}
					if proposal != nil {
						out.Choices = append(out.Choices, theoremChoice{Recipe: auxiliaryRecipe(*proposal), Auxiliary: proposal, MemoryID: memoryID})
						// Reserve both the independent lemma check and the goal check.
						width -= 2
					}
				}
				choices, err := chooseTheoremChoicesRanked(ctx, model, statement, out.Attempts, width, offline, &out.Pruning, out.Memory...)
				if err != nil {
					return t, err
				}
				out.Choices = append(out.Choices, choices...)
				if len(out.Choices) == 0 {
					out.Status = "unproved"
				}
			case "attempt":
				if err := validateContinuation(t); err != nil {
					return t, err
				}
				target, err := theoremTarget(statement, t.Input.Target)
				if err != nil {
					return t, err
				}
				source, err := proofSource(target, t.Input.Recipe)
				if err != nil {
					return t, err
				}
				proof := check(ctx, source, t.Input.Recipe)
				if err := ctx.Err(); err != nil {
					return t, err
				}
				out.Attempt = &theoremAttempt{Recipe: t.Input.Recipe, Target: t.Input.Target, NodeID: t.ID, ContinuationOf: t.Input.ContinuationOf, Proof: proof}
			case "auxiliary":
				if t.Input.Auxiliary == nil {
					return t, fmt.Errorf("missing auxiliary proposal")
				}
				source, err := auxiliaryProofSource(*t.Input.Auxiliary)
				if err != nil {
					return t, err
				}
				var proof FormalProof
				if witness := findArithmeticCounterexample(*t.Input.Auxiliary); witness != nil && !offline {
					proof = counterexampleReceipt(source, witness)
				} else {
					proof = check(ctx, source, t.Input.Auxiliary.Recipe)
				}
				if err := ctx.Err(); err != nil {
					return t, err
				}
				out.Auxiliary = &AuxiliaryReceipt{Proposal: *t.Input.Auxiliary, NodeID: t.ID, Proof: proof, MemoryID: t.Input.MemoryID}
			case "use-auxiliary":
				var receipt *AuxiliaryReceipt
				for _, parent := range t.Parents {
					if parent.Value.Auxiliary != nil && parent.Value.Auxiliary.NodeID == parent.ID {
						receipt = parent.Value.Auxiliary
					}
				}
				if receipt == nil || t.Input.Auxiliary == nil || receipt.Proposal != *t.Input.Auxiliary || receipt.MemoryID != t.Input.MemoryID || auxiliaryRecipe(receipt.Proposal) != t.Input.Recipe {
					return t, fmt.Errorf("invalid auxiliary dependency")
				}
				proof := FormalProof{Status: "error", Backend: "not-run", Diagnostic: "auxiliary lemma not verified", SourceSHA256: sourceDigest("")}
				if receipt.Proof.Status == "proved" && !offline {
					source, err := auxiliaryGoalSource(statement, *receipt)
					if err != nil {
						return t, err
					}
					proof = check(ctx, source, "use-auxiliary")
					if err := ctx.Err(); err != nil {
						return t, err
					}
				}
				out.Attempt = &theoremAttempt{Recipe: t.Input.Recipe, NodeID: t.ID, Proof: proof, Auxiliary: receipt}
			case "join":
				if len(t.Parents) < 2 {
					return t, fmt.Errorf("missing proof attempts")
				}
				out.Attempts = append(out.Attempts, t.Parents[0].Value.Attempts...)
				out.Memory = t.Parents[0].Value.Memory
				for _, parent := range t.Parents[1:] {
					if parent.Value.Attempt == nil {
						return t, fmt.Errorf("missing proof receipt")
					}
					a := *parent.Value.Attempt
					out.Attempts = append(out.Attempts, a)
					if a.Target == "" && a.Proof.Status == "proved" && !offline {
						out.Status = "proved"
					}
				}
				if !offline && readyToCompose(statement, out.Attempts) {
					break
				}
				if out.Status == "" && (t.Input.Round >= rounds || proofBudgetUsed(out.Attempts) >= budget) {
					out.Status = "unproved"
				}
			case "compose":
				if len(t.Parents) != 1+len(theoremTargets(statement)) {
					return t, fmt.Errorf("missing composition dependencies")
				}
				var receipts []*theoremAttempt
				for _, parent := range t.Parents {
					if parent.Value.Attempt == nil {
						out.Attempts = parent.Value.Attempts
						out.Memory = parent.Value.Memory
						continue
					}
					a := parent.Value.Attempt
					if a.NodeID != parent.ID {
						return t, fmt.Errorf("lemma receipt node mismatch")
					}
					receipts = append(receipts, a)
				}
				source, err := compositionSource(statement, receipts...)
				if err != nil {
					return t, err
				}
				proof := check(ctx, source, "compose")
				if err := ctx.Err(); err != nil {
					return t, err
				}
				out.Composition = &proof
				out.Status = "unproved"
				if !offline && proof.Status == "proved" {
					out.Status = "proved"
				}
			default:
				return t, fmt.Errorf("invalid theorem node role")
			}
			t.Input.Result = out
			return t, nil
		}),
		workflow.Transform("expand", func(ctx context.Context, t theoremTask) (theoremTask, error) {
			out := t.Input.Result
			if out.Status != "" {
				return t, (*graph).Seal(ctx, t.GraphID)
			}
			switch t.Input.Role {
			case "plan":
				deps := []string{t.ID}
				var nodes []dag.Node[theoremInput]
				for i, choice := range out.Choices {
					id := fmt.Sprintf("r%02d-proof-%d", t.Input.Round, i+1)
					parents := []string{t.ID}
					if choice.Auxiliary != nil {
						lemmaID := id + "-lemma"
						nodes = append(nodes,
							dag.Node[theoremInput]{ID: lemmaID, Input: theoremInput{Role: "auxiliary", Round: t.Input.Round, Auxiliary: choice.Auxiliary, MemoryID: choice.MemoryID}, DependsOn: parents},
							dag.Node[theoremInput]{ID: id, Input: theoremInput{Role: "use-auxiliary", Round: t.Input.Round, Recipe: choice.Recipe, Auxiliary: choice.Auxiliary, MemoryID: choice.MemoryID}, DependsOn: []string{t.ID, lemmaID}},
						)
						deps = append(deps, id)
						continue
					}
					if choice.ContinuationOf != "" {
						parents = append(parents, choice.ContinuationOf)
					}
					nodes = append(nodes, dag.Node[theoremInput]{ID: id, Input: theoremInput{Role: "attempt", Round: t.Input.Round, Recipe: choice.Recipe, Target: choice.Target, ContinuationOf: choice.ContinuationOf}, DependsOn: parents})
					deps = append(deps, id)
				}
				nodes = append(nodes, dag.Node[theoremInput]{ID: theoremJoinID(t.Input.Round), Input: theoremInput{Role: "join", Round: t.Input.Round}, DependsOn: deps})
				return t, appendTheorem(ctx, *graph, t.GraphID, nodes)
			case "join":
				if !offline && readyToCompose(statement, out.Attempts) {
					deps := []string{t.ID}
					for _, receipt := range verifiedTargets(statement, out.Attempts) {
						deps = append(deps, receipt.NodeID)
					}
					return t, appendTheorem(ctx, *graph, t.GraphID, []dag.Node[theoremInput]{{ID: "compose", Input: theoremInput{Role: "compose", Round: t.Input.Round}, DependsOn: deps}})
				}
				next := t.Input.Round + 1
				return t, appendTheorem(ctx, *graph, t.GraphID, []dag.Node[theoremInput]{{ID: theoremPlanID(next), Input: theoremInput{Role: "plan", Round: next}, DependsOn: []string{t.ID}}})
			default:
				return t, nil
			}
		}))
}

func awaitTheorem(ctx context.Context, graph *theoremGraph, id string) (dag.Result[theoremOutput], error) {
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	for {
		s, err := graph.Snapshot(ctx, id)
		if err != nil {
			return dag.Result[theoremOutput]{}, err
		}
		if s.Done() {
			return graph.Await(ctx, id)
		}
		if !s.Sealed && len(s.Nodes) > 0 && s.Terminal == len(s.Nodes) {
			if err := graph.Seal(ctx, id); err != nil {
				return dag.Result[theoremOutput]{}, err
			}
		}
		select {
		case <-ctx.Done():
			return dag.Result[theoremOutput]{}, ctx.Err()
		case <-ticker.C:
		}
	}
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
		return FormalProof{Status: "error", Backend: "offline-fixture", Source: source, SourceSHA256: fmt.Sprintf("%x", sha256.Sum256([]byte(source))), Diagnostic: "offline fixture: Lean not executed"}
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
	app, err := stepharbor.Open(ctx, stepharbor.Config{Storage: stepharbor.SQLite(db), Workers: 1})
	if err != nil {
		return TheoremReport{}, err
	}
	defer app.Close()
	var graph *theoremGraph
	plan, err := theoremPlan(statement, model, rounds, budget, offline, synthesize, check, &graph)
	if err != nil {
		return TheoremReport{}, err
	}
	version := fmt.Sprintf("10-%x", sha256.Sum256([]byte(fmt.Sprintf("%q/%q/%d/%d/%t/%q/%t", statement, model, rounds, budget, offline, identity, synthesize))))
	graph, err = stepharbor.BindDAG(app, "math-theorem", version, dag.Limits{MaxNodes: budget + 2*rounds + 1, MaxParallel: 1}, plan)
	if err != nil {
		return TheoremReport{}, err
	}
	if err := app.Start(ctx); err != nil {
		return TheoremReport{}, err
	}
	if !resume {
		if err := graph.Create(ctx, id, []dag.Node[theoremInput]{{ID: theoremPlanID(1), Input: theoremInput{Role: "plan", Round: 1, Memory: memory}}}); err != nil {
			return TheoremReport{}, err
		}
	}
	result, err := awaitTheorem(ctx, graph, id)
	if err != nil {
		return TheoremReport{}, err
	}
	report := TheoremReport{Kind: "theorem-research", Statement: statement, Model: model, Offline: offline, Lemmas: theoremLemmas(statement), Targets: theoremTargets(statement)}
	for _, node := range result.Nodes {
		if node.Status != dag.Succeeded {
			return TheoremReport{}, fmt.Errorf("theorem node %s %s: %s", node.ID, node.Status, node.Error)
		}
		value := result.Values[node.ID]
		report.Pruning.add(value.Pruning)
		report.GraphNodes = append(report.GraphNodes, DAGNodeReport{ID: node.ID, DependsOn: value.Parents, Status: node.Status})
		if value.Status != "" {
			if report.ProofStatus != "" {
				return TheoremReport{}, fmt.Errorf("multiple terminal theorem states")
			}
			report.ProofStatus = value.Status
			report.Attempts = value.Attempts
			report.Composition = value.Composition
			report.Memory = value.Memory
		}
	}
	if report.ProofStatus == "" {
		return TheoremReport{}, fmt.Errorf("missing terminal theorem state")
	}
	return report, nil
}
