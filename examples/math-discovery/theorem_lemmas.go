package main

import (
	"context"
	"crypto/sha256"
	"fmt"
	"strings"
)

// Only split an unambiguous outer conjunction. Quantifiers and implication
// at the outer level can change scope/precedence; leave them to whole-goal
// search. The original statement is always checked again during composition.
func splitConjunction(statement string) []string {
	depth := 0
	split := -1
	for i, r := range statement {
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
			if depth == 0 {
				if split >= 0 {
					return nil
				}
				split = i
			}
		}
	}
	if depth != 0 || split < 0 {
		return nil
	}
	left := strings.TrimSpace(statement[:split])
	right := strings.TrimSpace(statement[split+len("∧"):])
	if validateProposition(left) != nil || validateProposition(right) != nil {
		return nil
	}
	return []string{left, right}
}

func theoremTarget(statement, target string) (string, error) {
	if target == "" {
		return statement, nil
	}
	parts := splitConjunction(statement)
	if len(parts) == 2 {
		switch target {
		case "left":
			return parts[0], nil
		case "right":
			return parts[1], nil
		}
	}
	return "", fmt.Errorf("invalid proof target %q", target)
}

func verifiedPair(attempts []theoremAttempt) (*theoremAttempt, *theoremAttempt) {
	var left, right *theoremAttempt
	for i := range attempts {
		a := &attempts[i]
		if a.Proof.Status != "proved" || a.NodeID == "" {
			continue
		}
		switch a.Target {
		case "left":
			left = a
		case "right":
			right = a
		}
	}
	return left, right
}

func hasVerifiedPair(attempts []theoremAttempt) bool {
	left, right := verifiedPair(attempts)
	return left != nil && right != nil
}

// Allocate the bounded budget fairly between unresolved lemmas. Each target
// has its own recipe history and diagnostic feedback.
func chooseTheoremChoices(ctx context.Context, model, statement string, attempts []theoremAttempt, width int, offline bool) ([]theoremChoice, error) {
	parts := splitConjunction(statement)
	if len(parts) == 0 {
		recipes, err := chooseRecipes(ctx, model, statement, attempts, width, offline)
		var out []theoremChoice
		for _, r := range recipes {
			out = append(out, theoremChoice{Recipe: r})
		}
		return out, err
	}
	left, right := verifiedPair(attempts)
	var targets []string
	if left == nil {
		targets = append(targets, "left")
	}
	if right == nil {
		targets = append(targets, "right")
	}
	var out []theoremChoice
	for i, target := range targets {
		limit := (width - len(out) + len(targets) - i - 1) / (len(targets) - i)
		if limit <= 0 {
			break
		}
		var previous []theoremAttempt
		for _, a := range attempts {
			if a.Target == target {
				previous = append(previous, a)
			}
		}
		goal, err := theoremTarget(statement, target)
		if err != nil {
			return nil, err
		}
		recipes, err := chooseRecipes(ctx, model, goal, previous, limit, offline)
		if err != nil {
			return nil, err
		}
		for _, r := range recipes {
			out = append(out, theoremChoice{Recipe: r, Target: target})
		}
	}
	return out, nil
}

// Rebuild the proof from trusted recipe names; never concatenate stored
// arbitrary source. Verify receipt identity and replay both lemmas in Lean.
func sourceDigest(source string) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(source)))
}

func compositionSource(statement string, left, right *theoremAttempt) (string, error) {
	if left == nil || right == nil || left.Target != "left" || right.Target != "right" || left.NodeID == "" || right.NodeID == "" || left.NodeID == right.NodeID {
		return "", fmt.Errorf("missing independent lemma receipts")
	}
	parts := splitConjunction(statement)
	if len(parts) != 2 {
		return "", fmt.Errorf("unsupported composition")
	}
	for i, a := range []*theoremAttempt{left, right} {
		expected, err := proofSource(parts[i], a.Recipe)
		if err != nil || a.Proof.Status != "proved" || a.Proof.Source != expected || a.Proof.SourceSHA256 != sourceDigest(expected) {
			return "", fmt.Errorf("invalid lemma proof receipt")
		}
	}
	return "import Mathlib\nset_option autoImplicit false\nset_option maxHeartbeats 200000\n\n" +
		"theorem research_left : (" + parts[0] + ") := by\n  " + proofRecipes[left.Recipe] + "\n" +
		"theorem research_right : (" + parts[1] + ") := by\n  " + proofRecipes[right.Recipe] + "\n" +
		"theorem research_goal : (" + statement + ") := by\n  exact And.intro research_left research_right\n#print axioms research_goal\n", nil
}
