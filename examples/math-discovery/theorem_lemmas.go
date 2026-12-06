package main

import (
	"context"
	"crypto/sha256"
	"fmt"
	"sort"
	"strings"
)

// Only split unambiguous outer conjunctions. Strip enclosing parentheses
// for parsing, but preserve the original statement for the final check.
func splitConjunction(statement string) []string {
	s := strings.TrimSpace(statement)
	for strings.HasPrefix(s, "(") && strings.HasSuffix(s, ")") {
		depth := 0
		whole := true
		for i, r := range s {
			if r == '(' {
				depth++
			} else if r == ')' {
				depth--
			}
			if depth == 0 && i != len(s)-1 {
				whole = false
				break
			}
			if depth < 0 {
				return nil
			}
		}
		if !whole || depth != 0 {
			break
		}
		s = strings.TrimSpace(s[1 : len(s)-1])
	}
	depth, split := 0, -1
	for i, r := range s {
		switch r {
		case '(':
			depth++
		case ')':
			depth--
			if depth < 0 {
				return nil
			}
		case '∀', '∃', '→', '∨', '¬':
			if depth == 0 {
				return nil
			}
		case '∧':
			if depth == 0 && split < 0 {
				split = i // Lean conjunction associates to the right.
			}
		}
	}
	if depth != 0 || split < 0 {
		return nil
	}
	left := strings.TrimSpace(s[:split])
	right := strings.TrimSpace(s[split+len("∧"):])
	if validateProposition(left) != nil || validateProposition(right) != nil {
		return nil
	}
	return []string{left, right}
}

type TheoremTarget struct {
	ID        string
	Statement string
}

type goalTree struct {
	Target      TheoremTarget
	Left, Right *goalTree
}

func targetPath(parent, side string) string {
	if parent == "" {
		return side
	}
	return parent + "-" + side
}

func buildGoalTree(statement, path string, depth int) *goalTree {
	node := &goalTree{Target: TheoremTarget{ID: path, Statement: statement}}
	if depth >= 3 {
		return node
	}
	if parts := splitConjunction(statement); len(parts) == 2 {
		node.Left = buildGoalTree(parts[0], targetPath(path, "left"), depth+1)
		node.Right = buildGoalTree(parts[1], targetPath(path, "right"), depth+1)
	}
	return node
}

func (g *goalTree) leaves() []TheoremTarget {
	if g.Left == nil {
		return []TheoremTarget{g.Target}
	}
	return append(g.Left.leaves(), g.Right.leaves()...)
}

func theoremTargets(statement string) []TheoremTarget {
	return buildGoalTree(statement, "", 0).leaves()
}

func theoremLemmas(statement string) []string {
	targets := theoremTargets(statement)
	if len(targets) == 1 {
		return nil
	}
	out := make([]string, 0, len(targets))
	for _, target := range targets {
		out = append(out, target.Statement)
	}
	return out
}

func theoremTarget(statement, target string) (string, error) {
	for _, goal := range theoremTargets(statement) {
		if goal.ID == target {
			return goal.Statement, nil
		}
	}
	return "", fmt.Errorf("invalid proof target %q", target)
}

func verifiedTargets(statement string, attempts []theoremAttempt) []*theoremAttempt {
	targets := theoremTargets(statement)
	verified := make(map[string]*theoremAttempt, len(targets))
	for i := range attempts {
		a := &attempts[i]
		if a.Proof.Status == "proved" && a.NodeID != "" {
			verified[a.Target] = a
		}
	}
	var out []*theoremAttempt
	for _, goal := range targets {
		if a := verified[goal.ID]; a != nil {
			out = append(out, a)
		}
	}
	return out
}

func readyToCompose(statement string, attempts []theoremAttempt) bool {
	targets := theoremTargets(statement)
	return len(targets) > 1 && len(verifiedTargets(statement, attempts)) == len(targets)
}

// Allocate fairly across unresolved targets, prioritizing the least tried.
// Separate recipe histories prevent duplicate attempts on each subgoal.
func chooseTheoremChoices(ctx context.Context, model, statement string, attempts []theoremAttempt, width int, offline bool, memory ...ProofMemoryEntry) ([]theoremChoice, error) {
	return chooseTheoremChoicesRanked(ctx, model, statement, attempts, width, offline, nil, memory...)
}

func chooseTheoremChoicesRanked(ctx context.Context, model, statement string, attempts []theoremAttempt, width int, offline bool, stats *ProofPruningStats, memory ...ProofMemoryEntry) ([]theoremChoice, error) {
	if width <= 0 {
		return nil, nil
	}
	verified := map[string]bool{}
	for _, a := range verifiedTargets(statement, attempts) {
		verified[a.Target] = true
	}
	history := map[string][]theoremAttempt{}
	for _, a := range attempts {
		history[a.Target] = append(history[a.Target], a)
	}
	var targets []TheoremTarget
	for _, goal := range theoremTargets(statement) {
		if !verified[goal.ID] && len(history[goal.ID]) < len(recipeOrder) {
			targets = append(targets, goal)
		}
	}
	sort.SliceStable(targets, func(i, j int) bool {
		return len(history[targets[i].ID]) < len(history[targets[j].ID])
	})
	var out []theoremChoice
	for i, target := range targets {
		limit := (width - len(out) + len(targets) - i - 1) / (len(targets) - i)
		if limit <= 0 {
			break
		}
		recipes, err := chooseRecipesRanked(ctx, model, target.Statement, history[target.ID], limit, offline, stats, memoryForGoal(memory, target.Statement)...)
		if err != nil {
			return nil, err
		}
		if stats != nil {
			stats.SelectedOptions += len(recipes)
		}
		for _, recipe := range recipes {
			out = append(out, theoremChoice{Recipe: recipe, Target: target.ID, ContinuationOf: continuationParent(recipe, history[target.ID])})
		}
	}
	return out, nil
}

func sourceDigest(source string) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(source)))
}

func lemmaName(target string) string {
	return "research_" + strings.ReplaceAll(target, "-", "_")
}

func (g *goalTree) proofTerm() string {
	if g.Left == nil {
		return lemmaName(g.Target.ID)
	}
	term := func(child *goalTree) string {
		if child.Left == nil {
			return child.proofTerm()
		}
		return "(" + child.proofTerm() + ")"
	}
	return "And.intro " + term(g.Left) + " " + term(g.Right)
}

// Rebuild all leaf proofs from trusted recipes, not stored arbitrary code.
// The nested proof term is generated from the original proposition tree.
func compositionSource(statement string, receipts ...*theoremAttempt) (string, error) {
	tree := buildGoalTree(statement, "", 0)
	leaves := tree.leaves()
	if len(leaves) < 2 || len(receipts) != len(leaves) {
		return "", fmt.Errorf("missing independent lemma receipts")
	}
	byTarget := map[string]*theoremAttempt{}
	nodes := map[string]bool{}
	for _, a := range receipts {
		if a == nil || a.NodeID == "" || nodes[a.NodeID] || byTarget[a.Target] != nil {
			return "", fmt.Errorf("duplicate or missing lemma receipt")
		}
		nodes[a.NodeID] = true
		byTarget[a.Target] = a
	}
	source := "import Mathlib\nset_option autoImplicit false\nset_option maxHeartbeats 200000\n\n"
	for _, goal := range leaves {
		a := byTarget[goal.ID]
		if a == nil {
			return "", fmt.Errorf("missing lemma %s", goal.ID)
		}
		expected, err := proofSource(goal.Statement, a.Recipe)
		if err != nil || a.Proof.Status != "proved" || a.Proof.Source != expected || a.Proof.SourceSHA256 != sourceDigest(expected) {
			return "", fmt.Errorf("invalid lemma proof receipt")
		}
		tactic, err := recipeTactics(a.Recipe)
		if err != nil {
			return "", err
		}
		source += "theorem " + lemmaName(goal.ID) + " : (" + goal.Statement + ") := by\n  " + tactic + "\n"
	}
	return source + "theorem research_goal : (" + statement + ") := by\n  exact " + tree.proofTerm() + "\n#print axioms research_goal\n", nil
}
