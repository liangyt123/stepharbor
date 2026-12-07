package main

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

var localName = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9_]*✝?$`)
var arithmeticToken = regexp.MustCompile(`[a-zA-Z][a-zA-Z0-9_]*✝?|[0-9]+|[()+*^=<>≤≥≠-]`)

// closeDisplayedGoal proposes a closed arithmetic lemma, not a semantic
// reification of a Lean goal. Never execute the original diagnostic text.
func closeDisplayedGoal(g GoalDisplay) (string, error) {
	if len(g.Context) == 0 || len(g.Context) > 8 || len(g.Target) > 512 {
		return "", fmt.Errorf("unsupported local context size")
	}
	names := map[string]string{}
	seen := map[string]bool{}
	domain := ""
	var binders []string
	for _, line := range g.Context {
		if strings.HasPrefix(line, "case ") && len(binders) == 0 {
			continue
		}
		lhs, rhs, ok := strings.Cut(line, ":")
		if !ok || len(line) > 512 {
			return "", fmt.Errorf("unsupported local declaration")
		}
		lhs, rhs = strings.TrimSpace(lhs), strings.TrimSpace(rhs)
		ids := strings.Fields(lhs)
		if len(ids) < 1 || len(ids) > 4 {
			return "", fmt.Errorf("unsupported local names")
		}
		for _, id := range ids {
			if !localName.MatchString(id) || seen[id] || len(binders) >= 8 {
				return "", fmt.Errorf("unsupported local name")
			}
			seen[id] = true
			name := fmt.Sprintf("research_local_%d", len(binders)+1)
			typ := ""
			switch rhs {
			case "Nat", "ℕ":
				typ = "Nat"
			case "Int", "ℤ":
				typ = "Int"
			}
			if typ != "" {
				if domain != "" && domain != typ {
					return "", fmt.Errorf("mixed numeric domains")
				}
				domain = typ
				names[id] = name
			} else {
				if len(ids) != 1 {
					return "", fmt.Errorf("grouped hypotheses unsupported")
				}
				var err error
				typ, err = closedRelation(rhs, names)
				if err != nil {
					return "", err
				}
			}
			binders = append(binders, "("+name+" : "+typ+")")
		}
	}
	target, err := closedRelation(g.Target, names)
	if err != nil || domain == "" {
		return "", fmt.Errorf("unsupported local goal")
	}
	stmt := "∀ " + strings.Join(binders, " ") + ", " + target
	if err := validateStatement(stmt); err != nil {
		return "", err
	}
	return stmt, nil
}

// Re-render only known local numeric identifiers, bounded decimal literals
// and arithmetic tokens. Lean checks the resulting syntax and types. This
// does not reconstruct coercions or implicit arguments from pretty printing.
func closedRelation(s string, names map[string]string) (string, error) {
	if len(s) > 512 {
		return "", fmt.Errorf("relation too long")
	}
	var tokens []string
	pos, depth, comparisons := 0, 0, 0
	variable := false
	for _, span := range arithmeticToken.FindAllStringIndex(s, -1) {
		if strings.TrimSpace(s[pos:span[0]]) != "" {
			return "", fmt.Errorf("unsupported relation token")
		}
		token := s[span[0]:span[1]]
		pos = span[1]
		if name, ok := names[token]; ok {
			tokens = append(tokens, name)
			variable = true
			continue
		}
		switch token {
		case "(":
			depth++
		case ")":
			depth--
		case "=", "≠", "<", ">", "≤", "≥":
			if depth != 0 {
				return "", fmt.Errorf("nested comparison")
			}
			comparisons++
		case "+", "-", "*", "^":
		default:
			n, err := strconv.Atoi(token)
			if err != nil || n < 0 || n > 1000 {
				return "", fmt.Errorf("unsupported arithmetic atom")
			}
			token = strconv.Itoa(n)
		}
		if depth < 0 || depth > 8 {
			return "", fmt.Errorf("invalid parentheses")
		}
		tokens = append(tokens, token)
	}
	if strings.TrimSpace(s[pos:]) != "" || len(tokens) > 96 || depth != 0 || comparisons != 1 || !variable {
		return "", fmt.Errorf("unsupported comparison")
	}
	for i, t := range tokens {
		if t == "^" {
			if i+1 == len(tokens) {
				return "", fmt.Errorf("missing exponent")
			}
			n, err := strconv.Atoi(tokens[i+1])
			if err != nil || n < 0 || n > 8 {
				return "", fmt.Errorf("unsupported exponent")
			}
		}
	}
	return strings.Join(tokens, " "), nil
}

// The only source of local goals is a persisted ordinary unfinished proof.
func localLemma(p MathResult) (Candidate, string, error) {
	r := p.Proof
	c := Candidate{Statement: p.Statement, Path: p.ProofPath}
	if p.ProofStatus != "unknown" || r == nil || r.Status != "unproved" || r.Display == "" || r.GoalCount != 1 || len(r.Goals) != 1 || r.SourceSHA256 != digest(r.Source) || p.ProofPath == "" || p.ProofDepth != 1 {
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
	stmt, err := closeDisplayedGoal(r.Goals[0])
	return c, stmt, err
}

func resumeLocal(c *Candidate, parents []MathResult) (int, error) {
	if len(parents) != 2 {
		return 0, fmt.Errorf("context closure requires unfinished proof and proved local lemma")
	}
	var pending, proved *MathResult
	for i := range parents {
		p := &parents[i]
		switch p.ProofStatus {
		case "unknown":
			if pending != nil {
				return 0, fmt.Errorf("duplicate pending proof")
			}
			pending = p
		case "proved":
			if proved != nil {
				return 0, fmt.Errorf("duplicate lemma")
			}
			proved = p
		default:
			return 0, fmt.Errorf("invalid context dependency")
		}
	}
	if pending == nil || proved == nil {
		return 0, fmt.Errorf("missing context dependency")
	}
	original, stmt, err := localLemma(*pending)
	if err != nil || original.Statement != c.Statement || proved.Statement != stmt {
		return 0, fmt.Errorf("context lemma or original target mismatch")
	}
	c.ContextPrefix = original.Path
	return replayParents(c, []MathResult{*proved})
}
