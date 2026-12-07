package main

import (
	"fmt"

	"github.com/liangyt123/stepharbor/src/dag"
)

// The only source of local goals is a persisted ordinary unfinished proof.
func localLemma(p MathResult) (Candidate, string, error) {
	r := p.Proof
	c := Candidate{Statement: p.Statement, Path: p.ProofPath}
	if p.ProofStatus != "unknown" || r == nil || r.Status != "unproved" || r.Display == "" || r.SemanticGoal == nil || r.SourceSHA256 != digest(r.Source) || p.ProofPath == "" || p.ProofDepth != 1 {
		return c, "", fmt.Errorf("expected single unfinished ordinary proof")
	}
	if _, fixed := proofTemplate(c.Path); fixed {
		return c, "", fmt.Errorf("opaque template context")
	}
	src, err := source(c)
	if err != nil || src != r.Source {
		c.Statement = negation(p.Statement)
		src, err = source(c)
	}
	if err != nil || src != r.Source {
		return c, "", fmt.Errorf("unbound unfinished proof")
	}
	stmt := r.SemanticGoal.Statement
	if err := validateStatement(stmt); err != nil {
		return c, "", err
	}
	return c, stmt, nil
}

func resumeLocal(c *Candidate, parents []dag.Parent[MathResult]) (int, error) {
	if len(parents) != 2 {
		return 0, fmt.Errorf("context closure requires unfinished proof and proved local lemma")
	}
	var pending *MathResult
	provedIndex := -1
	for i := range parents {
		p := &parents[i].Value
		switch p.ProofStatus {
		case "unknown":
			if pending != nil {
				return 0, fmt.Errorf("duplicate pending proof")
			}
			pending = p
		case "proved":
			if provedIndex >= 0 {
				return 0, fmt.Errorf("duplicate lemma")
			}
			provedIndex = i
		default:
			return 0, fmt.Errorf("invalid context dependency")
		}
	}
	if pending == nil || provedIndex < 0 {
		return 0, fmt.Errorf("missing context dependency")
	}
	original, stmt, err := localLemma(*pending)
	if err != nil || original.Statement != c.Statement || parents[provedIndex].Value.Statement != stmt {
		return 0, fmt.Errorf("context lemma or original target mismatch")
	}
	c.ContextPrefix = original.Path
	return replayParents(c, parents[provedIndex:provedIndex+1])
}
