package main

import (
	"fmt"
	"strings"

	"github.com/liangyt123/stepharbor/src/dag"
)

const maxLemmaParents = 4
const maxLemmaDepth = 4
const maxCombinedSource = 32 << 10

// Internal proof input assembled only from durable DAG parent results.
// Never exposed in the external MathProofInput schema.
type lemmaReplay struct {
	Statement, Source, SourceSHA256 string
}

// Replay entire server-generated proofs in distinct namespaces, so nested
// combinations preserve their own local lemma names. The final verifier
// checks all declarations and the exact root proposition in a fresh Lean run.
func combinedSource(c Candidate) (string, error) {
	if (c.Path != "combine" && c.Path != "close-context") || c.Auxiliary != nil || c.Polynomial != nil || len(c.Leaves) > 0 || len(c.LemmaReplays) < 1 || len(c.LemmaReplays) > maxLemmaParents {
		return "", fmt.Errorf("invalid lemma composition")
	}
	if err := validateStatement(c.Statement); err != nil {
		return "", err
	}
	var out strings.Builder
	out.WriteString(header)
	seen := map[string]string{}
	var facts []string
	for i, p := range c.LemmaReplays {
		if (p.Statement == c.Statement && c.Path != "close-context") || seen[p.Statement] != "" || validateStatement(p.Statement) != nil || len(p.Source) > maxCombinedSource || p.SourceSHA256 != digest(p.Source) {
			return "", fmt.Errorf("invalid or duplicate lemma")
		}
		body, ok := strings.CutPrefix(p.Source, header)
		if !ok {
			return "", fmt.Errorf("only ordinary Lean proofs can be replayed")
		}
		body, ok = strings.CutSuffix(body, strings.TrimPrefix(footer, "\n"))
		if !ok {
			return "", fmt.Errorf("missing proof footer")
		}
		// The final declaration must match the certified parent proposition.
		const marker = "theorem research_goal : ("
		pos := strings.LastIndex(body, marker)
		if pos < 0 || !strings.HasPrefix(body[pos:], marker+p.Statement+") := by\n") {
			return "", fmt.Errorf("lemma target mismatch")
		}
		name := fmt.Sprintf("research_dep_%d", i+1)
		fmt.Fprintf(&out, "namespace %s\n%send %s\n\n", name, body, name)
		seen[p.Statement] = name + ".research_goal"
		facts = append(facts, fmt.Sprintf("have h_research_%d := %s.research_goal", i+1, name))
	}
	g := goals(c.Statement, "g", 0)
	tactics := ""
	if c.Path == "close-context" {
		if len(c.LemmaReplays) != 1 || c.ContextPrefix == "" {
			return "", fmt.Errorf("invalid context replay")
		}
		if _, fixed := proofTemplate(c.ContextPrefix); fixed {
			return "", fmt.Errorf("unsupported context prefix")
		}
		prefix, err := tacticPath(c.ContextPrefix)
		if err != nil {
			return "", err
		}
		tactics = prefix + "\n  apply research_dep_1.research_goal <;> assumption"
	} else if g.Left != nil && seen[g.Left.Statement] != "" && seen[g.Right.Statement] != "" {
		tactics = "exact And.intro " + seen[g.Left.Statement] + " " + seen[g.Right.Statement]
	} else {
		tactics = strings.Join(facts, "\n  ") + "\n  first | assumption | aesop | simp_all | omega | nlinarith"
	}
	out.WriteString(declaration("research_goal", c.Statement, tactics))
	out.WriteString(strings.TrimPrefix(footer, "\n"))
	if out.Len() > maxCombinedSource {
		return "", fmt.Errorf("combined proof exceeds source budget")
	}
	return out.String(), nil
}

func replayParents(c *Candidate, parents []dag.Parent[MathResult]) (int, error) {
	if len(parents) < 1 || len(parents) > maxLemmaParents {
		return 0, fmt.Errorf("composition requires 1..4 proved parents")
	}
	depth := 1
	for _, parent := range parents {
		p := parent.Value
		if p.ProofStatus != "proved" || p.Proof == nil || p.Proof.Status != "proved" || p.ProofDepth < 1 || p.ProofDepth >= maxLemmaDepth {
			return 0, fmt.Errorf("parent must be a certified positive proof within depth budget")
		}
		c.LemmaReplays = append(c.LemmaReplays, lemmaReplay{p.Statement, p.Proof.Source, p.Proof.SourceSHA256})
		depth = max(depth, p.ProofDepth+1)
	}
	if _, err := source(*c); err != nil {
		return 0, err
	}
	return depth, nil
}

// Only subgoals derived by the existing conservative conjunction splitter
// are selectable. No model-authored arbitrary Lean proposition is accepted.
func reviewedGoals(statement string) map[string]string {
	result := map[string]string{}
	if statement == "" {
		return result
	}
	var visit func(*goal)
	visit = func(g *goal) {
		result[g.ID] = g.Statement
		if g.Left != nil {
			visit(g.Left)
			visit(g.Right)
		}
	}
	visit(goals(statement, "g", 0))
	return result
}
