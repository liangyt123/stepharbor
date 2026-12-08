package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/liangyt123/stepharbor"
	"github.com/liangyt123/stepharbor/plugins/cache"
	"github.com/liangyt123/stepharbor/plugins/lean"
	"github.com/liangyt123/stepharbor/plugins/llm"
	"github.com/liangyt123/stepharbor/plugins/llm/ollama"
	"github.com/liangyt123/stepharbor/plugins/sage"
	policy "github.com/liangyt123/stepharbor/plugins/search"
	"github.com/liangyt123/stepharbor/src/dag"
	"github.com/liangyt123/stepharbor/src/scheduler"
	"github.com/liangyt123/stepharbor/src/search"
	"github.com/liangyt123/stepharbor/src/workflow"
)

type Candidate struct {
	Statement      string
	Path           string
	Target, Parent string
	Leaves         []Finding
	LemmaReplays   []lemmaReplay `json:",omitempty"`
	ContextPrefix  string        `json:",omitempty"`
	// A model can propose only typed arithmetic, never a Lean statement.
	Equality   *Equality
	Auxiliary  *Equality
	Polynomial *Polynomial
}
type Receipt struct {
	Status, Source, Diagnostic, SourceSHA256 string
	Counterexample                           *Witness
	NodeID, Display                          string
	Premises                                 []string
	Auxiliary                                *Receipt
	Polynomial                               *PolynomialResult
	FormalStatus                             string
	GoalCount                                int
	SemanticGoal                             *lean.ClosedGoal `json:",omitempty"`
	Goals                                    []GoalDisplay    `json:",omitempty"`
	Search                                   *CopilotAttempt
}
type Finding struct {
	Candidate Candidate
	Receipt   Receipt
}
type State struct {
	Round            int
	Status           string
	Findings         []Finding
	Memory           []Hint
	Composition      *Receipt
	Decisions        []BenchmarkDecision
	Pruning          ProofPruningStats
	SharedEvidence   []VectorEvidence
	ArithmeticMemory []ArithmeticMemory
}
type Config struct {
	Provider                                  string
	APIKey                                    string
	ChatTokenField                            string
	Sage                                      *sage.Client
	DB, ID, Model, Endpoint, Statement, Topic string
	Rounds, Budget                            int
	Offline, Resume                           bool
	Session                                   bool
	Benchmark                                 string
	PolynomialLean                            bool
	Rank                                      bool
	JevURL                                    string
	VectorURL                                 string
	Copilot                                   bool
	PlanModel, ReviewModel                    string
	Progress                                  bool
	Workers, GPUParallel, LeanParallel        int
	lanes                                     *scheduler.Lanes[string]
}
type input = policy.IterationInput[State, Candidate, Receipt]
type output = policy.IterationOutput[State, Candidate, Receipt]
type task = dag.Task[input, output]
type graph = stepharbor.GraphHandle[input, output]
type modelReply struct {
	Paths       []string
	Equalities  []Equality
	Auxiliary   *Equality
	Polynomials []Polynomial
	Order       []int
}
type proposer func(context.Context, string) (modelReply, error)
type verifier func(context.Context, Candidate) (Receipt, error)

var actions = []string{"intros", "abel", "decide", "push_neg", "simp_all", "intro", "constructor", "simp", "ring", "omega", "norm_num", "exact?", "aesop", "linarith", "nlinarith", "rfl", "assumption"}
var initialPaths = []string{"intros", "intros/simp", "intros/abel", "intros/omega", "intros/exact?", "abel", "intro/simp", "intro/ring", "intro/omega", "simp", "ring", "omega", "norm_num", "exact?", "aesop", "intro", "constructor", "linarith", "nlinarith", "rfl", "assumption", "decide", "induct-simp", "induct-omega", "cases-simp"}

func digest(s string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(s))) }

func tacticPath(path string) (string, error) {
	// Fixed templates only; no arbitrary model-produced Lean code.
	if tactic, ok := proofTemplate(path); ok {
		return tactic, nil
	}
	steps := strings.Split(path, "/")
	if len(steps) > 4 {
		return "", fmt.Errorf("path too long")
	}
	for i, step := range steps {
		ok := false
		for _, allowed := range actions {
			if step == allowed {
				ok = true
				break
			}
		}
		if !ok {
			if rendered := premiseTactic(step); rendered != "" {
				steps[i] = rendered
			} else {
				return "", fmt.Errorf("invalid tactic %q", step)
			}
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
		if !strings.ContainsRune(ascii+" ()[]:+-*/%^=<>.,∀∃→↔∧∨¬≠≤≥∣•ℕℤℚℝ", r) {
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
	if c.Path == "combine" || c.Path == "close-context" || len(c.LemmaReplays) > 0 {
		return combinedSource(c)
	}
	if c.Polynomial != nil {
		return polynomialSource(*c.Polynomial)
	}
	if len(c.Leaves) > 0 {
		return composition(c)
	}
	if c.Auxiliary != nil {
		return auxiliarySource(c)
	}
	if err := validateStatement(c.Statement); err != nil {
		return "", err
	}
	tactics, err := tacticPath(c.Path)
	if err != nil {
		return "", err
	}
	src := header + declaration("research_goal", c.Statement, tactics) + strings.TrimPrefix(footer, "\n")
	if c.Path == "copilot" {
		src = copilotSource(src)
	}
	return src, nil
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
func verify(project *lean.Project, offline bool, sessions ...*cache.Reader[struct{}, *lean.Session]) verifier {
	return func(ctx context.Context, c Candidate) (Receipt, error) {
		if len(sessions) > 0 && sessions[0] != nil {
			if err := checkWarmProject(ctx, project, sessions[0]); err != nil {
				return Receipt{}, err
			}
		}
		if c.Polynomial != nil {
			return verifyPolynomial(ctx, *c.Polynomial, project, offline)
		}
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
		if c.Path == "copilot" {
			attempt, err := copilotCheck(ctx, project, strings.TrimPrefix(s, "import LeanCopilot\n"))
			r.Status, r.Diagnostic = attempt.Status, attempt.Diagnostic
			if attempt.Source != s || attempt.SourceSHA256 != r.SourceSHA256 {
				return r, fmt.Errorf("Copilot target mismatch")
			}
			return r, err
		}
		if len(sessions) > 0 && len(c.Leaves) == 0 {
			if msg, matches, ok := parallelDiagnostics(ctx, sessions[0], s); ok {
				r.Diagnostic, r.Display, r.Premises = msg, unsolved(msg), matches
				r.GoalCount = countGoals(msg)
				r.Goals = displayedGoals(msg)
				return r, nil
			}
		}
		raw, err := leanCheck(ctx, project, s, 60*time.Second)
		if ctx.Err() != nil {
			return r, ctx.Err()
		}
		r.Diagnostic = string(raw[:min(len(raw), 2048)])
		if err == nil && allowedAxioms(string(raw)) {
			r.Status = "proved"
		} else if err != nil {
			r.Diagnostic = err.Error() + ": " + r.Diagnostic
			r.Display = unsolved(string(raw))
			r.GoalCount = countGoals(string(raw))
			r.Goals = displayedGoals(string(raw))
			if r.Display != "" && len(c.Leaves) == 0 {
				r.Premises = probePremises(ctx, project, s)
			}
		} else {
			r.Diagnostic = "missing or unapproved axiom receipt"
		}
		return r, nil
	}
}

func generate(c Config, ask proposer) func(context.Context, *State, int) ([]Candidate, error) {
	return func(ctx context.Context, s *State, limit int) ([]Candidate, error) {
		if c.Benchmark != "" {
			return polynomialCandidates(ctx, c, s, limit, ask)
		}
		seen := policy.Keys[string]{}
		for _, f := range s.Findings {
			if f.Candidate.Equality != nil {
				seen[equalityKey(*f.Candidate.Equality)] = true
			} else {
				a, b, ok := proofKeys(f.Candidate)
				if ok {
					seen[a], seen[b] = true, true
				}
			}
		}
		if c.Topic != "" {
			var proposals []Equality
			direction := "Explore the original topic."
			if fermatTopic(c.Topic) {
				direction += "\n" + fermatFacts + "\nThe current equality grammar has only x,y and fixed powers; propose relevant derived identities, not a claim to represent or solve the full three-variable equation."
			}
			if c.JevURL != "" {
				goal, width, probability, err := chooseResearch(ctx, c.JevURL, []string{"identity", "counterexample", "boundary-case"}, limit, c.Topic, feedback(s))
				if ctx.Err() != nil {
					return nil, ctx.Err()
				}
				d := BenchmarkDecision{Round: s.Round + 1, Width: limit, Source: "research-rules-fallback", Ranking: "rules"}
				if err == nil {
					limit, d.Width, d.Goal, d.Probability, d.Source = width, width, goal, probability, "jevany"
					direction += "\nResearch direction: " + goal
				}
				s.Decisions = append(s.Decisions, d)
				progress(c, "JevAny round=%d direction=%s width=%d decision=%s", d.Round, d.Goal, d.Width, d.Source)
			}
			if c.Offline {
				proposals = []Equality{{Domain: "Int", Left: fmt.Sprintf("x+%d", s.Round+1), Right: fmt.Sprintf("%d+x", s.Round+1), Path: "intro/ring"}, {Domain: "Nat", Left: fmt.Sprintf("x+%d", s.Round+1), Right: "x", Path: "intro/omega"}}
			} else {
				reply, err := ask(ctx, "Propose public arithmetic equalities about: "+c.Topic+". Return JSON with Equalities (at most "+fmt.Sprint(limit)+") containing Domain Nat or Int, Left, Right using x,y, decimal 0..1000, +,-,*, pow(base, exponent 0..8), Path one of intro/ring, intro/omega, intro/simp. At least one variable. Do not emit Lean source. Prior outcomes: "+feedback(s)+arithmeticFeedback(s.ArithmeticMemory)+"\n"+direction)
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
				if strings.Join(strings.Fields(e.Left), "") == strings.Join(strings.Fields(e.Right), "") || !initialPath(e.Path) || !seen.Admit(equalityKey(e)) {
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
		// Distribute the existing bounded frontier across unresolved leaves.
		s.Pruning.PlanningCalls++
		var groups [][]Candidate
		tree := goals(c.Statement, "g", 0)
		leaves := tree.leaves()
		if c.Copilot && tree.Left != nil {
			leaves = append([]*goal{{ID: "g", Statement: c.Statement}}, leaves...)
		}
		leaves = append(leaves, &goal{ID: "not", Statement: negation(c.Statement)})
		for _, leaf := range leaves {
			if leafProved(leaf, s) {
				continue
			}
			candidates := proofFrontier(s, leaf, seen)
			if c.Copilot && (leaf.ID == "g" || leaf.ID == "not") {
				candidates = append([]Candidate{{Statement: leaf.Statement, Target: leaf.ID, Path: "copilot"}}, candidates...)
			}
			if leaf.ID == "not" {
				for _, path := range []string{"norm_num", "simp", "decide", "neg-omega", "witness-zero", "witness-one", "witness-neg-one", "witness-two-zero"} {
					candidates = append(candidates, Candidate{Statement: leaf.Statement, Target: leaf.ID, Path: path})
				}
			}
			for _, hint := range s.Memory {
				if hint.Statement == leaf.Statement && hint.Proved && initialPath(hint.Path) {
					candidates = append(candidates, Candidate{Statement: leaf.Statement, Target: leaf.ID, Path: hint.Path})
				}
			}
			for _, path := range initialPaths {
				candidates = append(candidates, Candidate{Statement: leaf.Statement, Target: leaf.ID, Path: path})
			}
			groups = append(groups, candidates)
		}
		var available []Candidate
		s.Pruning.DeferredOptions += policy.Interleave(groups, 36, func(candidate Candidate) bool {
			a, b, ok := proofKeys(candidate)
			if !ok {
				return false
			}
			if !seen.Admit(a, b) {
				s.Pruning.DuplicatePaths++
				return false
			}
			available = append(available, candidate)
			return true
		})
		s.Pruning.OfferedOptions += len(available)
		var selected []string
		if !c.Offline && len(available) > 0 {
			options := make([]string, len(available))
			for i, v := range available {
				options[i] = v.Target + ":" + v.Path
			}
			reply, err := ask(ctx, "Choose at most "+fmt.Sprint(limit)+" exact options from "+strings.Join(options, ", ")+" for the trusted theorem "+c.Statement+". Target not means prove the exact negation of the original statement. Other targets are positive proof goals. Return JSON {Paths:[...]}. Prior outcomes: "+feedback(s))
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			if err == nil {
				selected = reply.Paths
			}
		}
		allowed := map[string]Candidate{}
		var keys []string
		for _, candidate := range available {
			key := candidate.Target + ":" + candidate.Path
			allowed[key] = candidate
			keys = append(keys, key)
		}
		// Both polarities must receive budget when two slots are available.
		preferNegative := s.Round%2 == 1
		if c.JevURL != "" && len(available) > 0 {
			choice, width, prob, err := chooseResearch(ctx, c.JevURL, []string{"prove", "refute"}, limit, c.Statement, feedback(s))
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			d := BenchmarkDecision{Round: s.Round + 1, Width: limit, Source: "proof-rules-fallback", Ranking: "rules"}
			if err == nil {
				preferNegative = choice == "refute"
				// Never let a learned policy starve either direction.
				if limit >= 2 {
					width = max(2, width)
				}
				limit = width
				d.Width, d.Goal, d.Probability, d.Source = width, choice, prob, "jevany"
			}
			s.Decisions = append(s.Decisions, d)
		}
		var out []Candidate
		if !c.Offline && tree.Left == nil && limit >= 3 && canTryAuxiliary(s) {
			var aux *Equality
			for _, h := range s.Memory {
				if h.Auxiliary != nil && h.Proved {
					aux = h.Auxiliary
					break
				}
			}
			if aux == nil {
				reply, err := ask(ctx, "Suggest one auxiliary public arithmetic equality relevant to the trusted theorem "+c.Statement+". JSON {Auxiliary:{Domain,Left,Right,Path}}; Nat or Int, variables x,y, decimal 0..1000, +,-,*, pow(base,0..8), fixed Path intro/ring, intro/omega, intro/simp. No Lean source; null if none. Prior outcomes: "+feedback(s))
				if ctx.Err() != nil {
					return nil, ctx.Err()
				}
				if err == nil {
					aux = reply.Auxiliary
				}
			}
			if aux != nil {
				candidate := Candidate{Statement: c.Statement, Target: tree.ID, Path: "auxiliary", Auxiliary: aux}
				if _, err := auxiliarySource(candidate); err == nil {
					out = append(out, candidate)
					limit--
					if len(out) == limit {
						return out, nil
					}
				}
			}
		}
		order := append(selected, keys...)
		take := func(negative bool) {
			if len(out) >= limit {
				return
			}
			for _, key := range order {
				candidate, ok := allowed[key]
				if ok && (candidate.Target == "not") == negative {
					out = append(out, candidate)
					s.Pruning.SelectedOptions++
					delete(allowed, key)
					return
				}
			}
		}
		if len(out) == 0 {
			take(preferNegative)
		}
		if len(out) == 1 {
			take(out[0].Target != "not")
		}
		for _, key := range order {
			if len(out) >= limit {
				break
			}
			if candidate, ok := allowed[key]; ok {
				out = append(out, candidate)
				s.Pruning.SelectedOptions++
				delete(allowed, key)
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
	if err := c.prepareParallel(); err != nil {
		return dag.Result[output]{}, err
	}
	ctx = c.parallelContext(ctx)
	modes := 0
	for _, v := range []string{c.Statement, c.Topic, c.Benchmark} {
		if v != "" {
			modes++
		}
	}
	if c.Rounds < 1 || c.Rounds > 8 || c.Budget < 1 || c.Budget > 24 || c.ID == "" || modes != 1 || (c.Benchmark != "" && c.Benchmark != "fixed" && c.Benchmark != "coverage") {
		return dag.Result[output]{}, fmt.Errorf("choose one theorem, topic or benchmark (fixed/coverage); rounds 1–8, budget 1–24")
	}
	if (c.Rank && (c.Offline || c.Benchmark == "")) || (c.JevURL != "" && (c.Offline || (c.Benchmark != "coverage" && c.Topic == "" && c.Statement == ""))) {
		return dag.Result[output]{}, fmt.Errorf("ranking requires online benchmark; JevAny requires online coverage, discovery or proof")
	}
	if c.VectorURL != "" && (c.Offline || (c.Benchmark == "" && c.Topic == "")) || c.Copilot && (c.Offline || (c.Benchmark != "" && !c.PolynomialLean)) {
		return dag.Result[output]{}, fmt.Errorf("vector memory requires online benchmark or discovery; Copilot requires online mode and polynomial-lean for benchmarks")
	}
	if c.Statement != "" {
		if err := validateStatement(c.Statement); err != nil {
			return dag.Result[output]{}, err
		}
		if err := validateStatement(negation(c.Statement)); err != nil {
			return dag.Result[output]{}, fmt.Errorf("negated theorem exceeds proposition limits: %w", err)
		}
	} else if len(c.Topic) > 4000 {
		return dag.Result[output]{}, fmt.Errorf("topic too long")
	}
	limits := search.Limits{MaxRounds: c.Rounds, MaxPerRound: 3, MaxCandidates: c.Budget}
	version := "6-" + digest(fmt.Sprintf("%q/%q/%q/%q/%d/%d/%t/%q/%q/%t/%t/%q/%q/%t", c.Statement, c.Topic, c.Model, c.Endpoint, c.Rounds, c.Budget, c.Offline, identity+fmt.Sprint(c.Session), c.Benchmark, c.PolynomialLean, c.Rank, c.JevURL, c.VectorURL, c.Copilot))
	if c.Provider != "" && c.Provider != "ollama" {
		version = "provider-" + digest(version+"/"+c.Provider+"/"+c.ChatTokenField)
	}
	seed := &State{}
	if c.VectorURL != "" && !c.Resume {
		var err error
		if c.Topic != "" {
			seed.ArithmeticMemory, err = arithmeticMemory(ctx, c, nil, false)
		} else {
			seed.SharedEvidence, err = vectorMemory(ctx, c, nil, false)
		}
		if err != nil {
			return dag.Result[output]{}, err
		}
	}
	if !c.Offline && !c.Resume && c.Statement != "" {
		var err error
		seed.Memory, err = loadHints(ctx, c.DB, identity, goals(c.Statement, "g", 0))
		if err != nil {
			return dag.Result[output]{}, err
		}
	}
	tree := goals(c.Statement, "g", 0)
	return policy.RunExpandingGraph(ctx, c.graphConfig(), policy.GraphRun[input]{Name: "math-temp", Version: c.parallelVersion(version), ID: c.ID, Resume: c.Resume, Observe: graphProgress(c), Limits: dag.Limits{MaxNodes: c.Budget + 2*c.Rounds + 1, MaxParallel: max(1, c.Workers)}, Nodes: []dag.Node[input]{{ID: "r01-plan", Input: input{Role: "plan", Round: 1, Seed: seed}}}}, func(g **graph) (*workflow.Plan[task, output], error) {
		return policy.IterationPlan("math-temp-node", "6", policy.Iteration[State, Candidate, Receipt]{
			Strategy: search.Strategy[*State, Candidate, Receipt]{Generate: func(ctx context.Context, s *State, limit int) ([]Candidate, error) {
				return generate(c, ask)(c.parallelContext(ctx), s, limit)
			}, Update: func(_ context.Context, s *State, rows []search.Evaluation[Candidate, Receipt]) (*State, error) {
				for _, row := range rows {
					s.Findings = append(s.Findings, Finding{row.Candidate, row.Value})
					if c.Statement != "" && !c.Offline && row.Value.Status == "proved" {
						status := ""
						switch {
						case row.Candidate.Target == "g" && row.Candidate.Statement == c.Statement:
							status = "proved"
						case row.Candidate.Target == "not" && row.Candidate.Statement == negation(c.Statement):
							status = "refuted"
						}
						if status != "" {
							if s.Status != "" && s.Status != status {
								return nil, fmt.Errorf("contradictory certified results")
							}
							s.Status = status
						}
					}
				}
				s.Round++
				if c.Statement != "" && !c.Offline && completed(tree, s) != nil {
					if s.Status == "refuted" {
						return nil, fmt.Errorf("certified negation conflicts with proved conjunction leaves")
					}
					return s, nil
				}
				if s.Status == "" {
					_, status := limits.Next(s.Round, used(s), c.Benchmark == "coverage" && len(missingCoverage(s)) == 0)
					s.Status = string(status)
				}
				return s, nil
			}, Stop: func(s *State) bool { return s.Status != "" }},
			Width: func(s *State, _ int) int { n, _ := limits.Next(s.Round, used(s), false); return n }, Empty: func(s *State) { s.Status = "no_candidates" },
			Verify: func(ctx context.Context, t task, candidate Candidate) (Receipt, error) {
				ctx = c.parallelContext(ctx)
				start := time.Now()
				progress(c, "node=%s verifying candidate", t.ID)
				defer func() { progress(c, "node=%s verification returned after %s", t.ID, elapsed(start)) }()
				if candidate.Auxiliary != nil {
					return verifyAuxiliary(ctx, t, candidate, check, c.Offline)
				}
				if err := checkContinuation(t, candidate); err != nil {
					return Receipt{}, err
				}
				r, err := checked(ctx, candidate, check, c.Offline)
				if err != nil {
					return r, err
				}
				r.NodeID = t.ID
				return r, nil
			},
			Branch: func(round, i int, candidate Candidate) []dag.Node[input] {
				parents := []string{fmt.Sprintf("r%02d-plan", round)}
				if candidate.Auxiliary != nil {
					id := fmt.Sprintf("r%02d-check-%d", round, i+1)
					lemma := id + "-lemma"
					return []dag.Node[input]{{ID: lemma, Input: input{Role: "lemma", Round: round, Index: i}, DependsOn: parents}, {ID: id, Input: input{Role: "verify", Round: round, Index: i}, DependsOn: []string{parents[0], lemma}}}
				}
				if candidate.Parent != "" {
					parents = append(parents, candidate.Parent)
				}
				return []dag.Node[input]{{ID: fmt.Sprintf("r%02d-check-%d", round, i+1), Input: input{Role: "verify", Round: round, Index: i}, DependsOn: parents}}
			},
			Final: func(round int, s *State) *dag.Node[input] {
				if c.Statement == "" || c.Offline {
					return nil
				}
				leaves := completed(tree, s)
				if leaves == nil {
					return nil
				}
				deps := []string{fmt.Sprintf("r%02d-join", round)}
				for _, f := range leaves {
					deps = append(deps, f.Receipt.NodeID)
				}
				return &dag.Node[input]{ID: "compose", Input: input{Role: "final", Round: round}, DependsOn: deps}
			},
			Finish: func(ctx context.Context, t task, s *State) error {
				ctx = c.parallelContext(ctx)
				leaves := completed(tree, s)
				if len(t.Parents) != 1+len(leaves) || len(leaves) == 0 {
					return fmt.Errorf("missing leaf dependencies")
				}
				for i, f := range leaves {
					parent := t.Parents[i+1]
					if parent.ID != f.Receipt.NodeID || parent.Value.Receipt == nil || parent.Value.Receipt.SourceSHA256 != f.Receipt.SourceSHA256 || parent.Value.Receipt.Status != "proved" {
						return fmt.Errorf("invalid leaf dependency")
					}
				}
				receipt, err := checked(ctx, Candidate{Statement: c.Statement, Leaves: leaves}, check, c.Offline)
				if err != nil {
					return err
				}
				receipt.NodeID = t.ID
				s.Composition = &receipt
				s.Status = receipt.Status
				return nil
			},
		}, g)
	})
}

func final(result dag.Result[output]) (State, error) {
	var state *State
	for _, n := range result.Nodes {
		v, ok := result.Values[n.ID]
		if n.Status != dag.Succeeded || !ok {
			return State{}, fmt.Errorf("node %s: %s: %s", n.ID, n.Status, n.Error)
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

func modelProposer(c Config) proposer {
	return func(ctx context.Context, prompt string) (modelReply, error) {
		return modelJSON[modelReply](ctx, c, prompt)
	}
}

func modelJSON[T any](ctx context.Context, c Config, prompt string, validators ...func(T) error) (T, error) {
	start := time.Now()
	progress(c, "model=%s generating structured output (deadline=300s)", c.Model)
	config := llm.OutputConfig{Timeout: 300 * time.Second, Structured: true, Retries: 2, OnAttempt: func(attempt int, cause error) {
		if cause != nil {
			progress(c, "model=%s attempt=%d rejected: %v", c.Model, attempt, cause)
		} else {
			progress(c, "model=%s attempt=%d/3 started", c.Model, attempt)
		}
	}}
	lane := "gpu"
	if c.Provider == "openai-compatible" {
		lane = "model"
	}
	out, err := resourceCall(ctx, lane, func() (T, error) {
		switch c.Provider {
		case "openai-compatible":
			return llm.ChatJSON(ctx, llm.ChatConfig{OutputConfig: config, Endpoint: c.Endpoint, APIKey: c.APIKey, Model: c.Model, TokenLimitField: c.ChatTokenField, MaxResponseBytes: 1 << 20}, prompt, validators...)
		case "", "ollama":
			keepAlive := any("2m")
			if c.Copilot {
				keepAlive = 0
			}
			return ollama.GenerateJSON(ctx, ollama.Config{Endpoint: c.Endpoint, Timeout: config.Timeout, MaxResponseBytes: 1 << 20, Structured: config.Structured, Retries: config.Retries, OnAttempt: config.OnAttempt}, map[string]any{"model": c.Model, "prompt": prompt, "keep_alive": keepAlive, "think": true, "options": map[string]any{"num_ctx": 8192, "num_predict": 4096}}, validators...)
		default:
			var zero T
			return zero, fmt.Errorf("unknown LLM provider")
		}
	})
	if err != nil {
		progress(c, "model=%s failed after %s: %v", c.Model, elapsed(start), err)
	} else {
		progress(c, "model=%s accepted after %s", c.Model, elapsed(start))
	}
	return out, err
}
