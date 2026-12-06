package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"stepharbor"
	"stepharbor/plugins/lean"
	"stepharbor/plugins/llm/ollama"
	policy "stepharbor/plugins/search"
	"stepharbor/src/dag"
	"stepharbor/src/search"
	"stepharbor/src/workflow"
)

type Candidate struct {
	Statement string
	Path      string
	// A model can propose only typed arithmetic, never a Lean statement.
	Equality *Equality
}
type Receipt struct {
	Status, Source, Diagnostic, SourceSHA256 string
	Counterexample                           *Witness
}
type Finding struct {
	Candidate Candidate
	Receipt   Receipt
}
type State struct {
	Round    int
	Status   string
	Findings []Finding
}
type Config struct {
	DB, ID, Model, Endpoint, Statement, Topic string
	Rounds, Budget                            int
	Offline, Resume                           bool
}
type input = policy.IterationInput[State, Candidate, Receipt]
type output = policy.IterationOutput[State, Candidate, Receipt]
type task = dag.Task[input, output]
type graph = stepharbor.GraphHandle[input, output]
type modelReply struct {
	Paths      []string
	Equalities []Equality
}
type proposer func(context.Context, string) (modelReply, error)
type verifier func(context.Context, Candidate) (Receipt, error)

var actions = []string{"intro", "constructor", "simp", "ring", "omega", "norm_num", "exact?", "aesop", "linarith", "nlinarith", "rfl", "assumption"}
var initialPaths = []string{"intro/simp", "intro/ring", "intro/omega", "simp", "ring", "omega", "norm_num", "exact?", "aesop", "intro", "constructor", "linarith", "nlinarith", "rfl", "assumption"}

func digest(s string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(s))) }

func tacticPath(path string) (string, error) {
	steps := strings.Split(path, "/")
	if len(steps) > 4 {
		return "", fmt.Errorf("path too long")
	}
	for _, step := range steps {
		ok := false
		for _, allowed := range actions {
			if step == allowed {
				ok = true
				break
			}
		}
		if !ok {
			return "", fmt.Errorf("invalid tactic %q", step)
		}
	}
	return strings.Join(steps, "\n  "), nil
}

// This is a lexical restriction on a trusted, human-reviewed proposition, not a Lean sandbox.
func validateStatement(s string) error {
	if len(s) == 0 || len(s) > 4096 {
		return fmt.Errorf("invalid proposition length")
	}
	const ascii = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_"
	for _, r := range s {
		if !strings.ContainsRune(ascii+" ():+-*/^=<>.,∀∃→∧∨¬≠≤≥ℕℤℚℝ", r) {
			return fmt.Errorf("unsupported proposition character %q", r)
		}
	}
	for _, bad := range []string{":=", "--", "/-", "-/", ".."} {
		if strings.Contains(s, bad) {
			return fmt.Errorf("invalid proposition syntax")
		}
	}
	for _, word := range strings.FieldsFunc(s, func(r rune) bool { return !strings.ContainsRune(ascii, r) }) {
		switch word {
		case "by", "sorry", "sorryAx", "admit", "axiom", "theorem", "def", "opaque", "unsafe", "import", "run_tac", "run_elab", "set_option", "let", "in", "do", "match", "macro", "elab", "syntax", "where", "have", "show", "fun", "nomatch", "if", "then", "else":
			return fmt.Errorf("unsupported proposition token %q", word)
		}
	}
	return nil
}

func source(c Candidate) (string, error) {
	if err := validateStatement(c.Statement); err != nil {
		return "", err
	}
	tactics, err := tacticPath(c.Path)
	if err != nil {
		return "", err
	}
	return "import Mathlib\nset_option autoImplicit false\nset_option maxHeartbeats 200000\n\ntheorem research_goal : (" + c.Statement + ") := by\n  " + tactics + "\n#print axioms research_goal\n", nil
}
func allowedAxioms(output string) bool {
	for _, line := range strings.Split(output, "\n") {
		line = strings.TrimSpace(line)
		if line == "'research_goal' does not depend on any axioms" {
			return true
		}
		const prefix = "'research_goal' depends on axioms: ["
		if !strings.HasPrefix(line, prefix) || !strings.HasSuffix(line, "]") {
			continue
		}
		for _, a := range strings.Split(strings.TrimSuffix(strings.TrimPrefix(line, prefix), "]"), ",") {
			switch strings.TrimSpace(a) {
			case "propext", "Classical.choice", "Quot.sound":
			default:
				return false
			}
		}
		return true
	}
	return false
}
func verify(project *lean.Project, offline bool) verifier {
	return func(ctx context.Context, c Candidate) (Receipt, error) {
		s, err := source(c)
		if err != nil {
			return Receipt{}, err
		}
		r := Receipt{Status: "unproved", Source: s, SourceSHA256: digest(s)}
		if c.Equality != nil {
			statement, w, err := inspectEquality(*c.Equality)
			if err != nil || statement != c.Statement {
				return r, fmt.Errorf("invalid equality candidate")
			}
			if w != nil {
				r.Status, r.Counterexample = "refuted", w
				return r, nil
			}
		}
		if offline {
			r.Diagnostic = "offline fixture; Lean not executed"
			return r, nil
		}
		raw, err := project.Check(ctx, s, 60*time.Second)
		if ctx.Err() != nil {
			return r, ctx.Err()
		}
		r.Diagnostic = string(raw[:min(len(raw), 2048)])
		if err == nil && allowedAxioms(string(raw)) {
			r.Status = "proved"
		} else if err != nil {
			r.Diagnostic = err.Error() + ": " + r.Diagnostic
		} else {
			r.Diagnostic = "missing or unapproved axiom receipt"
		}
		return r, nil
	}
}

func generate(c Config, ask proposer) func(context.Context, *State, int) ([]Candidate, error) {
	return func(ctx context.Context, s *State, limit int) ([]Candidate, error) {
		seen := policy.Keys[string]{}
		for _, f := range s.Findings {
			if f.Candidate.Equality != nil {
				seen[equalityKey(*f.Candidate.Equality)] = true
			} else {
				seen[f.Candidate.Path] = true
			}
		}
		if c.Topic != "" {
			var proposals []Equality
			if c.Offline {
				proposals = []Equality{{Domain: "Int", Left: fmt.Sprintf("x+%d", s.Round+1), Right: fmt.Sprintf("%d+x", s.Round+1), Path: "intro/ring"}, {Domain: "Nat", Left: fmt.Sprintf("x+%d", s.Round+1), Right: "x", Path: "intro/omega"}}
			} else {
				reply, err := ask(ctx, "Propose public arithmetic equalities about: "+c.Topic+". Return JSON with Equalities (at most "+fmt.Sprint(limit)+") containing Domain Nat or Int, Left, Right using x,y, decimal 0..1000, +,-,*, pow(base, exponent 0..8), Path one of intro/ring, intro/omega, intro/simp. At least one variable. Do not emit Lean source. Prior outcomes: "+feedback(s))
				if err != nil {
					return nil, err
				}
				proposals = reply.Equalities
			}
			var out []Candidate
			for _, e := range proposals[:min(len(proposals), 32)] {
				statement, _, err := inspectEquality(e)
				if err != nil {
					continue
				}
				if _, err := tacticPath(e.Path); err != nil || !seen.Admit(equalityKey(e)) {
					continue
				}
				copy := e
				out = append(out, Candidate{Statement: statement, Path: e.Path, Equality: &copy})
				if len(out) == limit {
					break
				}
			}
			return out, nil
		}
		// The framework owns candidate admission and iteration; these scores are mathematical search policy only.
		var groups [][]string
		var parents []policy.Branch[Finding]
		for _, f := range s.Findings {
			if f.Receipt.Status == "unproved" && strings.Contains(f.Receipt.Diagnostic, "unsolved goals") && len(strings.Split(f.Candidate.Path, "/")) < 4 {
				parents = append(parents, policy.Branch[Finding]{Value: f, Score: -len(strings.Split(f.Candidate.Path, "/"))})
			}
		}
		for _, f := range policy.Beam(parents, policy.BeamConfig{Min: 2, Max: 6}) {
			var paths []string
			for _, action := range actions {
				paths = append(paths, f.Candidate.Path+"/"+action)
			}
			groups = append(groups, paths)
		}
		groups = append(groups, initialPaths)
		var available []string
		policy.Interleave(groups, 36, func(path string) bool {
			if !seen.Admit(path) {
				return false
			}
			available = append(available, path)
			return true
		})
		if len(available) == 0 {
			return nil, nil
		}
		allowed := map[string]bool{}
		for _, path := range available {
			allowed[path] = true
		}
		var selected []string
		if !c.Offline {
			reply, err := ask(ctx, "Choose at most "+fmt.Sprint(limit)+" exact paths from "+strings.Join(available, ", ")+" for the trusted theorem "+c.Statement+". Return JSON {Paths:[...]}. Prior outcomes: "+feedback(s))
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			if err == nil {
				selected = reply.Paths
			}
		}
		var out []Candidate
		for _, path := range append(selected, available...) {
			if !allowed[path] {
				continue
			}
			delete(allowed, path)
			out = append(out, Candidate{Statement: c.Statement, Path: path})
			if len(out) == limit {
				break
			}
		}
		return out, nil
	}
}
func feedback(s *State) string {
	type hint struct{ Path, Statement, Status, Diagnostic string }
	var hints []hint
	for _, f := range s.Findings[max(0, len(s.Findings)-8):] {
		r := f.Receipt
		hints = append(hints, hint{f.Candidate.Path, f.Candidate.Statement, r.Status, r.Diagnostic[:min(len(r.Diagnostic), 400)]})
	}
	raw, _ := json.Marshal(hints)
	return string(raw)
}

func run(ctx context.Context, c Config, identity string, ask proposer, check verifier) (dag.Result[output], error) {
	if c.Rounds < 1 || c.Rounds > 8 || c.Budget < 1 || c.Budget > 24 || c.ID == "" || (c.Statement == "") == (c.Topic == "") {
		return dag.Result[output]{}, fmt.Errorf("choose one theorem or topic; rounds 1–8, budget 1–24")
	}
	if c.Statement != "" {
		if err := validateStatement(c.Statement); err != nil {
			return dag.Result[output]{}, err
		}
	} else if len(c.Topic) > 4000 {
		return dag.Result[output]{}, fmt.Errorf("topic too long")
	}
	limits := search.Limits{MaxRounds: c.Rounds, MaxPerRound: 3, MaxCandidates: c.Budget}
	version := "1-" + digest(fmt.Sprintf("%q/%q/%q/%q/%d/%d/%t/%q", c.Statement, c.Topic, c.Model, c.Endpoint, c.Rounds, c.Budget, c.Offline, identity))
	return policy.RunExpandingGraph(ctx, stepharbor.Config{Storage: stepharbor.SQLite(c.DB), Workers: 1}, policy.GraphRun[input]{Name: "math-temp", Version: version, ID: c.ID, Resume: c.Resume, Limits: dag.Limits{MaxNodes: c.Budget + 2*c.Rounds, MaxParallel: 1}, Nodes: []dag.Node[input]{{ID: "r01-plan", Input: input{Role: "plan", Round: 1, Seed: &State{}}}}}, func(g **graph) (*workflow.Plan[task, output], error) {
		return policy.IterationPlan("math-temp-node", "1", policy.Iteration[State, Candidate, Receipt]{
			Strategy: search.Strategy[*State, Candidate, Receipt]{Generate: generate(c, ask), Update: func(_ context.Context, s *State, rows []search.Evaluation[Candidate, Receipt]) (*State, error) {
				for _, row := range rows {
					s.Findings = append(s.Findings, Finding{row.Candidate, row.Value})
					if c.Statement != "" && !c.Offline && row.Value.Status == "proved" {
						s.Status = "proved"
					}
				}
				s.Round++
				if s.Status == "" {
					_, status := limits.Next(s.Round, len(s.Findings), false)
					s.Status = string(status)
				}
				return s, nil
			}, Stop: func(s *State) bool { return s.Status != "" }},
			Width: func(s *State, _ int) int { n, _ := limits.Next(s.Round, len(s.Findings), false); return n }, Empty: func(s *State) { s.Status = "no_candidates" },
			Verify: func(ctx context.Context, _ task, candidate Candidate) (Receipt, error) {
				r, err := check(ctx, candidate)
				if err != nil {
					return r, err
				}
				expected, err := source(candidate)
				if err != nil || r.Source != expected || r.SourceSHA256 != digest(expected) {
					return r, fmt.Errorf("invalid proof receipt")
				}
				if c.Offline && r.Status == "proved" {
					return r, fmt.Errorf("offline verifier cannot certify")
				}
				return r, nil
			},
			Branch: func(round, i int, _ Candidate) []dag.Node[input] {
				return []dag.Node[input]{{ID: fmt.Sprintf("r%02d-check-%d", round, i+1), Input: input{Role: "verify", Round: round, Index: i}, DependsOn: []string{fmt.Sprintf("r%02d-plan", round)}}}
			}}, g)
	})
}

func final(result dag.Result[output]) (State, error) {
	var state *State
	for _, n := range result.Nodes {
		v, ok := result.Values[n.ID]
		if n.Status != dag.Succeeded || !ok {
			return State{}, fmt.Errorf("node %s: %s", n.ID, n.Status)
		}
		if v.State != nil && v.State.Status != "" {
			if state != nil {
				return State{}, fmt.Errorf("multiple final states")
			}
			state = v.State
		}
	}
	if state == nil {
		return State{}, fmt.Errorf("no final state")
	}
	return *state, nil
}

func ollamaProposer(c Config) proposer {
	return func(ctx context.Context, prompt string) (modelReply, error) {
		return ollama.GenerateJSON[modelReply](ctx, ollama.Config{Endpoint: c.Endpoint, Timeout: 300 * time.Second, MaxResponseBytes: 1 << 20}, map[string]any{"model": c.Model, "prompt": prompt, "keep_alive": "2m", "think": true, "options": map[string]any{"num_ctx": 8192, "num_predict": 4096}})
	}
}
