package main

import (
	"context"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"strconv"
	"strings"
	"time"

	"stepharbor/plugins/llm/ollama"
)

// A proposal is data, not Lean source. A small arithmetic expression grammar
// is rendered by the application. No arbitrary model identifiers or tactics.
type AuxiliaryProposal struct {
	Domain string
	Left   string
	Right  string
	Recipe string
	Use    string
}

type AuxiliaryReceipt struct {
	Proposal AuxiliaryProposal
	NodeID   string
	Proof    FormalProof
	MemoryID string
}

func proofBudgetUsed(attempts []theoremAttempt) int {
	used := len(attempts)
	for _, a := range attempts {
		if a.Auxiliary != nil {
			used++
		}
	}
	return used
}

func shouldProposeAuxiliary(attempts []theoremAttempt) bool {
	for _, a := range attempts {
		if a.Auxiliary != nil {
			return false // one bounded auxiliary branch per run
		}
	}
	for _, a := range attempts {
		if a.Proof.Status == "error" && len(a.Proof.RemainingGoals) > 0 {
			return true
		}
	}
	return false
}

func auxiliaryRecipe(p AuxiliaryProposal) string {
	raw, _ := json.Marshal(p)
	return "auxiliary:" + sourceDigest(string(raw))[:16]
}

func auxiliaryExpr(source, domain string, vars map[string]bool) (string, error) {
	if len(source) == 0 || len(source) > 200 {
		return "", fmt.Errorf("invalid auxiliary expression length")
	}
	for _, r := range source {
		if !strings.ContainsRune("xypow0123456789 +-*(),", r) {
			return "", fmt.Errorf("unsupported auxiliary expression character")
		}
	}
	expr, err := parser.ParseExpr(source)
	if err != nil {
		return "", err
	}
	var render func(ast.Expr, int) (string, error)
	render = func(e ast.Expr, depth int) (string, error) {
		if depth > 8 {
			return "", fmt.Errorf("auxiliary expression too deep")
		}
		switch v := e.(type) {
		case *ast.ParenExpr:
			return render(v.X, depth+1)
		case *ast.Ident:
			if v.Name != "x" && v.Name != "y" {
				break
			}
			vars[v.Name] = true
			return v.Name, nil
		case *ast.BasicLit:
			n, err := strconv.Atoi(v.Value)
			if v.Kind == token.INT && err == nil && n >= 0 && n <= 1000 {
				return fmt.Sprintf("(%d : %s)", n, domain), nil
			}
		case *ast.BinaryExpr:
			if v.Op != token.ADD && v.Op != token.SUB && v.Op != token.MUL {
				break
			}
			left, err := render(v.X, depth+1)
			if err != nil {
				return "", err
			}
			right, err := render(v.Y, depth+1)
			if err != nil {
				return "", err
			}
			return "(" + left + " " + v.Op.String() + " " + right + ")", nil
		case *ast.CallExpr:
			name, ok := v.Fun.(*ast.Ident)
			if !ok || name.Name != "pow" || len(v.Args) != 2 || v.Ellipsis.IsValid() {
				break
			}
			exp, ok := v.Args[1].(*ast.BasicLit)
			if !ok || exp.Kind != token.INT {
				break
			}
			n, err := strconv.Atoi(exp.Value)
			if err != nil || n < 0 || n > 8 {
				break
			}
			base, err := render(v.Args[0], depth+1)
			if err != nil {
				return "", err
			}
			return fmt.Sprintf("(%s ^ %d)", base, n), nil
		}
		return "", fmt.Errorf("unsupported auxiliary expression")
	}
	return render(expr, 0)
}

func auxiliaryStatement(p AuxiliaryProposal) (string, error) {
	if p.Domain != "Nat" && p.Domain != "Int" {
		return "", fmt.Errorf("unsupported auxiliary domain")
	}
	switch p.Recipe {
	case "ring", "norm_num", "omega", "intro_ring", "intro_omega", "intro_simp", "intro_nlinarith", "intro_linarith":
	default:
		return "", fmt.Errorf("unsupported auxiliary proof recipe")
	}
	switch p.Use {
	case "exact_search", "aesop", "simp_all", "omega", "linarith", "nlinarith":
	default:
		return "", fmt.Errorf("unsupported auxiliary application")
	}
	vars := map[string]bool{}
	left, err := auxiliaryExpr(p.Left, p.Domain, vars)
	if err != nil {
		return "", err
	}
	right, err := auxiliaryExpr(p.Right, p.Domain, vars)
	if err != nil {
		return "", err
	}
	var names []string
	for _, name := range []string{"x", "y"} {
		if vars[name] {
			names = append(names, name)
		}
	}
	if len(names) == 0 {
		return "", fmt.Errorf("auxiliary lemma must quantify a variable")
	}
	return "∀ " + strings.Join(names, " ") + " : " + p.Domain + ", " + left + " = " + right, nil
}

func auxiliaryProofSource(p AuxiliaryProposal) (string, error) {
	statement, err := auxiliaryStatement(p)
	if err != nil {
		return "", err
	}
	return proofSource(statement, p.Recipe)
}

func auxiliaryGoalSource(statement string, receipt AuxiliaryReceipt) (string, error) {
	if err := validateProposition(statement); err != nil {
		return "", err
	}
	expected, err := auxiliaryProofSource(receipt.Proposal)
	if err != nil || receipt.NodeID == "" || receipt.Proof.Status != "proved" || receipt.Proof.Source != expected || receipt.Proof.SourceSHA256 != sourceDigest(expected) {
		return "", fmt.Errorf("unverified or altered auxiliary receipt")
	}
	lemma, err := auxiliaryStatement(receipt.Proposal)
	if err != nil {
		return "", err
	}
	tactic := proofRecipes[receipt.Proposal.Use]
	if receipt.Proposal.Use == "simp_all" {
		tactic = "simp_all"
	}
	if tactic == "" {
		return "", fmt.Errorf("unsupported auxiliary use")
	}
	return "import Mathlib\nset_option autoImplicit false\nset_option maxHeartbeats 200000\n\n" +
		"theorem research_aux : (" + lemma + ") := by\n  " + proofRecipes[receipt.Proposal.Recipe] + "\n" +
		"theorem research_goal : (" + statement + ") := by\n  intros\n  have h_research_aux := research_aux\n  " + tactic + "\n#print axioms research_goal\n", nil
}

func proposeAuxiliary(ctx context.Context, model, statement string, history []theoremAttempt) (*AuxiliaryProposal, error) {
	var goals []string
	for _, a := range history[max(0, len(history)-3):] {
		goals = append(goals, a.Proof.RemainingGoals...)
	}
	proposal, err := requestAuxiliary(ctx, model, fmt.Sprintf("Propose one useful independent arithmetic auxiliary equality for the exact goal, not a proof or a restatement. Return JSON object with Domain (Nat or Int), Left and Right (expressions using x,y, nonnegative integers <=1000, +,-,*, parentheses, pow(base, exponent 0..8)), Recipe (ring,norm_num,omega,intro_ring,intro_omega,intro_simp,intro_nlinarith,intro_linarith), Use (exact_search,aesop,simp_all,omega,linarith,nlinarith). At least one variable. Return {} if not useful. Never output Lean code. Original goal: %s. Remaining goals: %v.", statement, goals))
	if err != nil || proposal == nil {
		return proposal, err
	}
	lemma, err := auxiliaryStatement(*proposal)
	if err != nil || lemma == statement {
		return nil, nil
	}
	return proposal, nil
}

func requestAuxiliary(ctx context.Context, model, prompt string) (*AuxiliaryProposal, error) {
	payload := map[string]any{
		"model": model, "stream": false, "format": "json", "keep_alive": 0,
		"options": map[string]any{"num_ctx": 4096, "num_predict": 512},
		"prompt":  prompt,
	}
	applyThinkingOptions(payload, model, true)
	proposal, err := ollama.GenerateJSON[AuxiliaryProposal](ctx, ollama.Config{Endpoint: ollamaURL() + "/api/generate", Timeout: 300 * time.Second, MaxResponseBytes: 1 << 20}, payload)
	if err != nil {
		return nil, ctx.Err()
	}
	if _, err := auxiliaryStatement(proposal); err != nil {
		return nil, nil
	}
	return &proposal, nil
}

// checkAuxiliary centralizes the domain verification pipeline shared by
// theorem search and discovery: build trusted source, look for an exact
// witness, run the independent checker if needed, validate its receipt.
func checkAuxiliary(ctx context.Context, proposal AuxiliaryProposal, counterexamples bool, check theoremChecker) (FormalProof, error) {
	source, err := auxiliaryProofSource(proposal)
	if err != nil {
		return FormalProof{}, err
	}
	var proof FormalProof
	if witness := findArithmeticCounterexample(proposal); counterexamples && witness != nil {
		proof = counterexampleReceipt(source, witness)
	} else {
		return checkedProof(ctx, source, proposal.Recipe, check)
	}
	return proof, ctx.Err()
}

// checkedProof is the single receipt boundary for formal proof execution.
// A backend must return evidence for exactly the source it was asked to check.
func checkedProof(ctx context.Context, source, recipe string, check theoremChecker) (FormalProof, error) {
	proof := check(ctx, source, recipe)
	if err := ctx.Err(); err != nil {
		return FormalProof{}, err
	}
	if proof.Source != source || proof.SourceSHA256 != sourceDigest(source) {
		return FormalProof{}, fmt.Errorf("invalid proof receipt")
	}
	return proof, nil
}
