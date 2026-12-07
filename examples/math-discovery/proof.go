package main

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/liangyt123/stepharbor/plugins/lean"
)

// Split only unambiguous outer conjunctions, never distribute quantifiers.
type goal struct {
	ID, Statement string
	Left, Right   *goal
}

func goals(statement, id string, depth int) *goal {
	g := &goal{ID: id, Statement: statement}
	if depth == 3 {
		return g
	}
	s := strings.TrimSpace(statement)
	for strings.HasPrefix(s, "(") && strings.HasSuffix(s, ")") {
		d, whole := 0, true
		for i, r := range s {
			if r == '(' {
				d++
			}
			if r == ')' {
				d--
			}
			if d < 0 || (d == 0 && i != len(s)-1) {
				whole = false
				break
			}
		}
		if !whole || d != 0 {
			break
		}
		s = strings.TrimSpace(s[1 : len(s)-1])
	}
	d, split := 0, -1
	for i, r := range s {
		switch r {
		case '(':
			d++
		case ')':
			d--
		case '∀', '∃', '→', '∨', '¬':
			if d == 0 {
				return g
			}
		case '∧':
			if d == 0 && split < 0 {
				split = i
			}
		}
		if d < 0 {
			return g
		}
	}
	if d != 0 || split < 0 {
		return g
	}
	l, r := strings.TrimSpace(s[:split]), strings.TrimSpace(s[split+len("∧"):])
	if validateStatement(l) != nil || validateStatement(r) != nil {
		return g
	}
	g.Left, g.Right = goals(l, id+"l", depth+1), goals(r, id+"r", depth+1)
	return g
}
func (g *goal) leaves() []*goal {
	if g.Left == nil {
		return []*goal{g}
	}
	return append(g.Left.leaves(), g.Right.leaves()...)
}
func (g *goal) term() string {
	if g.Left == nil {
		return "research_" + g.ID
	}
	return "(And.intro " + g.Left.term() + " " + g.Right.term() + ")"
}
func completed(g *goal, s *State) []Finding {
	if g.Left == nil {
		return nil
	}
	var out []Finding
	for _, leaf := range g.leaves() {
		found := false
		for _, f := range s.Findings {
			if f.Candidate.Target == leaf.ID && f.Candidate.Statement == leaf.Statement && f.Receipt.Status == "proved" {
				out = append(out, f)
				found = true
				break
			}
		}
		if !found {
			return nil
		}
	}
	return out
}

const header = "import Mathlib\nset_option autoImplicit false\nset_option maxHeartbeats 200000\n\n"
const footer = "\n#print axioms research_goal\n"

func declaration(name, statement, tactics string) string {
	return "theorem " + name + " : (" + statement + ") := by\n  " + tactics + "\n"
}
func composition(c Candidate) (string, error) {
	g := goals(c.Statement, "g", 0)
	leaves := g.leaves()
	if len(leaves) < 2 || len(leaves) != len(c.Leaves) {
		return "", fmt.Errorf("missing composition leaves")
	}
	result := header
	for i, leaf := range leaves {
		f := c.Leaves[i]
		p := f.Candidate
		if len(p.Leaves) > 0 {
			return "", fmt.Errorf("nested composition")
		}
		expected, err := source(p)
		if err != nil || p.Target != leaf.ID || p.Statement != leaf.Statement || len(p.Leaves) > 0 || f.Receipt.Status != "proved" || f.Receipt.Source != expected || f.Receipt.SourceSHA256 != digest(expected) {
			return "", fmt.Errorf("invalid leaf receipt")
		}
		tactics, err := tacticPath(p.Path)
		if err != nil {
			return "", err
		}
		result += declaration("research_"+leaf.ID, leaf.Statement, tactics)
	}
	return result + declaration("research_goal", c.Statement, "exact "+g.term()) + strings.TrimPrefix(footer, "\n"), nil
}

var premiseName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_']*(\.[A-Za-z_][A-Za-z0-9_']*)*$`)
var premiseLine = regexp.MustCompile(`^([A-Za-z_][A-Za-z0-9_'.]*)\s*:\s*\S`)

func premiseTactic(action string) string {
	kind, name, ok := strings.Cut(action, ":")
	if !ok || (kind != "apply" && kind != "exact") || len(name) > 160 || !premiseName.MatchString(name) {
		return ""
	}
	return kind + " _root_.«" + strings.ReplaceAll(name, ".", "».«") + "»"
}
func premises(raw string) []string {
	var out []string
	seen := map[string]bool{}
	info := false
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimSpace(line)
		if _, tail, ok := strings.Cut(line, "info:"); ok {
			info = true
			line = strings.TrimSpace(tail)
		} else if strings.Contains(line, "error:") || strings.Contains(line, "warning:") || strings.HasPrefix(line, "⊢") {
			info = false
		}
		if !info {
			continue
		}
		m := premiseLine.FindStringSubmatch(line)
		if len(m) == 2 && len(m[1]) <= 160 && premiseName.MatchString(m[1]) && !seen[m[1]] {
			out = append(out, m[1])
			seen[m[1]] = true
			if len(out) == 8 {
				break
			}
		}
	}
	return out
}

// GoalDisplay is a bounded rendering of Lean diagnostics, not a semantic AST.
// Context includes local declarations and case labels in the displayed order.
type GoalDisplay struct {
	Context []string
	Target  string
}

func goalLines(raw string) []string {
	_, tail, ok := strings.Cut(raw, "unsolved goals")
	if !ok || len(tail) > 16384 || strings.Count(raw, "unsolved goals") != 1 {
		return nil
	}
	var lines []string
	hasGoal := false
	for _, line := range strings.Split(tail, "\n") {
		line = strings.TrimSpace(line)
		if strings.Contains(line, "Proof.lean:") || strings.Contains(line, "error:") || strings.Contains(line, "warning:") || strings.Contains(line, "info:") {
			break
		}
		if line == "" {
			continue
		}
		hasGoal = hasGoal || strings.HasPrefix(line, "⊢")
		lines = append(lines, line)
	}
	if !hasGoal {
		return nil
	}
	return lines
}

func unsolved(raw string) string {
	lines := goalLines(raw)
	if len(lines) == 0 {
		return ""
	}
	return digest(strings.Join(lines, "\n"))
}

func displayedGoals(raw string) []GoalDisplay {
	lines := goalLines(raw)
	var out []GoalDisplay
	var local []string
	for _, line := range lines {
		if strings.HasPrefix(line, "⊢") {
			if len(out) == 4 {
				return nil
			}
			out = append(out, GoalDisplay{Context: local, Target: strings.TrimSpace(strings.TrimPrefix(line, "⊢"))})
			local = nil
		} else {
			local = append(local, line)
		}
	}
	// Do not mislabel trailing/multiline output as a new local context.
	if len(local) > 0 {
		return nil
	}
	return out
}

func diagnostics(ctx context.Context, session *lean.Session, src string) (string, []string, bool) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	if session != nil {
		d, err := session.Diagnostics(ctx, src)
		if err == nil && d != nil {
			var msg string
			valid := true
			for _, item := range d.Diagnostics {
				if item.Severity == 1 && strings.HasPrefix(strings.TrimSpace(item.Message), "unsolved goals") && msg == "" {
					msg = item.Message
				} else if item.Severity == 1 || item.Severity == 2 {
					valid = false
				}
			}
			if valid && unsolved(msg) != "" {
				probe, err := session.Diagnostics(ctx, strings.TrimSuffix(src, footer)+"\n  find"+footer)
				if err == nil && probe != nil {
					var lines []string
					for _, item := range probe.Diagnostics {
						if item.Severity == 3 {
							lines = append(lines, "info: "+item.Message)
						}
					}
					return msg, premises(strings.Join(lines, "\n")), true
				}
			}
		}
	}
	return "", nil, false
}
func probePremises(ctx context.Context, p *lean.Project, src string) []string {
	raw, _ := leanCheck(ctx, p, strings.TrimSuffix(src, footer)+"\n  find"+footer, 20*time.Second)
	return premises(string(raw))
}

func leafProved(g *goal, s *State) bool {
	for _, f := range s.Findings {
		if f.Candidate.Target == g.ID && f.Candidate.Statement == g.Statement && f.Receipt.Status == "proved" {
			return true
		}
	}
	return false
}
func initialPath(path string) bool {
	if _, ok := proofTemplate(path); ok {
		return path != "copilot"
	}
	for _, p := range initialPaths {
		if p == path {
			return true
		}
	}
	return false
}
func checked(ctx context.Context, c Candidate, check verifier, offline bool) (Receipt, error) {
	r, err := check(ctx, c)
	if err != nil {
		return r, err
	}
	expected, err := source(c)
	if err == nil && r.Search != nil {
		if (c.Polynomial == nil && (c.Equality == nil || c.Auxiliary != nil || c.Parent != "" || len(c.Leaves) > 0)) || offline || r.Search.Source != copilotSource(expected) || r.Search.SourceSHA256 != digest(r.Search.Source) || (r.Search.Status != "proved" && r.Search.Status != "unproved") {
			return r, fmt.Errorf("invalid Copilot receipt")
		}
		if r.Search.Status == "proved" {
			if r.FormalStatus != "proved" || (c.Equality != nil && r.Status != "proved") {
				return r, fmt.Errorf("missing Copilot certification")
			}
			expected = r.Search.Source
		}
	}
	if err != nil || r.Source != expected || r.SourceSHA256 != digest(expected) {
		return r, fmt.Errorf("invalid proof receipt")
	}
	if c.Polynomial != nil {
		expected, err := inspectPolynomial(*c.Polynomial)
		if err != nil || r.Polynomial == nil || *r.Polynomial != expected || (r.Status == "equal") != expected.Equal || (r.Status != "equal" && r.Status != "unequal") {
			return r, fmt.Errorf("invalid polynomial receipt")
		}
	}
	if offline && (r.Status == "proved" || r.FormalStatus == "proved") {
		return r, fmt.Errorf("offline verifier cannot certify")
	}
	return r, ctx.Err()
}
func checkContinuation(t task, c Candidate) error {
	if c.Parent == "" {
		if c.Path == "copilot" && (c.Target == "g" || c.Target == "not") {
			return nil
		}
		if !initialPath(c.Path) && c.Equality == nil && c.Polynomial == nil {
			return fmt.Errorf("unapproved initial path")
		}
		return nil
	}
	if len(t.Parents) != 2 || t.Parents[1].ID != c.Parent || t.Parents[1].Value.Receipt == nil {
		return fmt.Errorf("missing continuation dependency")
	}
	r := t.Parents[1].Value.Receipt
	i := strings.LastIndex(c.Path, "/")
	if i < 0 || r.Status != "unproved" || r.Display == "" || r.NodeID != c.Parent {
		return fmt.Errorf("invalid continuation receipt")
	}
	expected, err := source(Candidate{Statement: c.Statement, Path: c.Path[:i]})
	if err != nil || r.Source != expected || r.SourceSHA256 != digest(expected) {
		return fmt.Errorf("wrong continuation source")
	}
	step := c.Path[i+1:]
	if premiseTactic(step) != "" {
		for _, name := range r.Premises {
			if step == "apply:"+name || step == "exact:"+name {
				return nil
			}
		}
		return fmt.Errorf("unretrieved premise")
	}
	return nil
}

// An auxiliary candidate reserves two checks, regardless of whether its
// dependent goal is skipped after the lemma fails.
func used(s *State) int {
	n := len(s.Findings)
	for _, f := range s.Findings {
		if f.Candidate.Auxiliary != nil {
			n++
		}
	}
	return n
}
func negation(statement string) string { return "¬ (" + statement + ")" }

// These fixed proof recipes are verified as complete propositions by Lean.
// A failed witness recipe remains unproved, never a refutation.
func proofTemplate(path string) (string, bool) {
	var recipes = map[string]string{
		"copilot":          "search_proof",
		"induct-simp":      "intro n\n  induction n <;> simp_all",
		"induct-omega":     "intro n\n  induction n <;> omega",
		"cases-simp":       "intro h\n  cases h <;> simp_all",
		"neg-omega":        "push_neg\n  omega",
		"witness-zero":     "push_neg\n  exact ⟨0, by norm_num⟩",
		"witness-one":      "push_neg\n  exact ⟨1, by norm_num⟩",
		"witness-neg-one":  "push_neg\n  exact ⟨-1, by norm_num⟩",
		"witness-two-zero": "push_neg\n  exact ⟨0, 0, by norm_num⟩",
	}
	t, ok := recipes[path]
	return t, ok
}

func canTryAuxiliary(s *State) bool {
	failed := false
	for _, f := range s.Findings {
		if f.Candidate.Auxiliary != nil {
			return false
		}
		failed = failed || f.Receipt.Display != "" && f.Receipt.Status == "unproved"
	}
	return failed
}
func auxiliaryCandidate(c Candidate) (Candidate, error) {
	if c.Auxiliary == nil {
		return Candidate{}, fmt.Errorf("missing auxiliary")
	}
	e := *c.Auxiliary
	statement, _, err := inspectEquality(e)
	if err != nil || statement == c.Statement || !initialPath(e.Path) {
		return Candidate{}, fmt.Errorf("invalid auxiliary")
	}
	return Candidate{Statement: statement, Path: e.Path, Equality: &e}, nil
}
func auxiliarySource(c Candidate) (string, error) {
	if err := validateStatement(c.Statement); err != nil {
		return "", err
	}
	lemma, err := auxiliaryCandidate(c)
	if err != nil {
		return "", err
	}
	tactics, err := tacticPath(lemma.Path)
	if err != nil {
		return "", err
	}
	return header + declaration("research_aux", lemma.Statement, tactics) + declaration("research_goal", c.Statement, "intros\n  have h_research_aux := research_aux\n  first | simp_all | omega | nlinarith | aesop") + strings.TrimPrefix(footer, "\n"), nil
}
func verifyAuxiliary(ctx context.Context, t task, c Candidate, check verifier, offline bool) (Receipt, error) {
	lemma, err := auxiliaryCandidate(c)
	if err != nil {
		return Receipt{}, err
	}
	if t.Input.Role == "lemma" {
		r, err := checked(ctx, lemma, check, offline)
		r.NodeID = t.ID
		return r, err
	}
	if len(t.Parents) != 2 || t.Parents[1].Value.Receipt == nil {
		return Receipt{}, fmt.Errorf("missing auxiliary dependency")
	}
	r := t.Parents[1].Value.Receipt
	expected, err := source(lemma)
	if err != nil || r.NodeID != t.Parents[1].ID || r.Source != expected || r.SourceSHA256 != digest(expected) {
		return Receipt{}, fmt.Errorf("invalid auxiliary receipt")
	}
	if r.Status != "proved" || offline {
		return Receipt{Status: "unproved", Diagnostic: "auxiliary not verified; goal not run", SourceSHA256: digest(""), NodeID: t.ID, Auxiliary: r}, nil
	}
	out, err := checked(ctx, c, check, offline)
	out.NodeID, out.Auxiliary = t.ID, r
	return out, err
}
