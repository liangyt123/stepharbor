package main

import (
	"fmt"
	"strings"
)

// Fixed, audited actions. No model text is interpolated as Lean code.
var continuationActions = []string{
	"simp", "omega", "ring", "norm_num", "assumption", "rfl",
	"intro", "constructor", "exact_search", "aesop", "linarith", "nlinarith",
}

var primitiveTactics = map[string]string{
	"intro":          "intro",
	"constructor":    "constructor",
	"assumption":     "assumption",
	"rfl":            "rfl",
	"premise_search": "skip",
}

const maxProofSteps = 4
const maxContinuationOptions = 36

func recipeTactics(recipe string) (string, error) {
	steps := strings.Split(recipe, "/")
	if len(steps) > maxProofSteps {
		return "", fmt.Errorf("proof path exceeds %d segments", maxProofSteps)
	}
	var tactics []string
	for i, step := range steps {
		if i > 0 && !isContinuationAction(step) {
			return "", fmt.Errorf("unsupported continuation action %q", step)
		}
		tactic := proofRecipes[step]
		if tactic == "" {
			tactic = primitiveTactics[step]
		}
		if tactic == "" && i > 0 {
			tactic = premiseTactic(step)
		}
		if tactic == "" {
			return "", fmt.Errorf("unknown proof recipe %q", step)
		}
		tactics = append(tactics, tactic)
	}
	return strings.Join(tactics, "\n  "), nil
}

func isContinuationAction(action string) bool {
	if premiseTactic(action) != "" {
		return true
	}
	for _, allowed := range continuationActions {
		if action == allowed {
			return true
		}
	}
	return false
}

func canContinue(a theoremAttempt) bool {
	// A reported goal is a hint, not a saved executable Lean state.
	// Every continuation replays the full path from the original theorem.
	if a.Proof.Status != "error" || a.NodeID == "" || len(a.Proof.RemainingGoals) == 0 {
		return false
	}
	_, err := recipeTactics(a.Recipe)
	return err == nil && len(strings.Split(a.Recipe, "/")) < maxProofSteps
}

func continuationParent(recipe string, previous []theoremAttempt) string {
	i := strings.LastIndex(recipe, "/")
	if i < 0 {
		return ""
	}
	for _, a := range previous {
		if a.Recipe == recipe[:i] && canContinue(a) && allowsPremise(a, recipe[i+1:]) {
			return a.NodeID
		}
	}
	return ""
}

func availableRecipes(previous []theoremAttempt, offline bool) []string {
	out, _ := rankedAvailableRecipes(previous, offline)
	return out
}

func rankedAvailableRecipes(previous []theoremAttempt, offline bool) ([]string, ProofPruningStats) {
	var stats ProofPruningStats
	seen := map[string]bool{}
	rendered := map[string]bool{}
	for _, a := range previous {
		seen[a.Recipe] = true
		if code, err := recipeTactics(a.Recipe); err == nil {
			rendered[code] = true
		}
	}
	var out []string
	add := func(recipe string) {
		if seen[recipe] {
			stats.DuplicatePaths++
			return
		}
		code, err := recipeTactics(recipe)
		if err != nil {
			return
		}
		if rendered[code] {
			stats.DuplicatePaths++
			return
		}
		out = append(out, recipe)
		seen[recipe], rendered[code] = true, true
	}
	if !offline {
		parents := rankedContinuationParents(previous, &stats)
		tried := triedProofCode(previous)
		actions := make([][]string, len(parents))
		for i, a := range parents {
			actions[i] = remainingContinuationActions(a, tried)
		}
		// Interleave candidates instead of allowing a single prefix with
		// many library matches to consume the entire frontier.
		for offset := 0; ; offset++ {
			active := false
			for i, a := range parents {
				if offset >= len(actions[i]) {
					continue
				}
				active = true
				if len(out) >= maxContinuationOptions {
					stats.DeferredOptions++
					continue
				}
				add(a.Recipe + "/" + actions[i][offset])
			}
			if !active {
				break
			}
		}
	}
	for _, name := range recipeOrder {
		add(name)
	}
	if !offline {
		for _, name := range []string{"intro", "constructor", "assumption", "rfl", "premise_search"} {
			add(name)
		}
	}
	return out, stats
}

// An extension may only consume the actual failed predecessor on the
// same target. The parent is a real native DAG dependency, not just a hint.
func validateContinuation(t theoremTask) error {
	recipe := t.Input.Recipe
	if _, err := recipeTactics(recipe); err != nil {
		return err
	}
	i := strings.LastIndex(recipe, "/")
	if i < 0 {
		if t.Input.ContinuationOf != "" {
			return fmt.Errorf("initial path has unexpected predecessor")
		}
		return nil
	}
	for _, p := range t.Parents {
		if p.ID != t.Input.ContinuationOf || p.Value.Attempt == nil {
			continue
		}
		a := p.Value.Attempt
		if a.NodeID == p.ID && a.Target == t.Input.Target && a.Recipe == recipe[:i] && canContinue(*a) && allowsPremise(*a, recipe[i+1:]) {
			return nil
		}
	}
	return fmt.Errorf("missing valid continuation predecessor")
}
