package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"strings"
	"time"

	"stepharbor"
	"stepharbor/plugins/lean"
	"stepharbor/plugins/sage"
	"stepharbor/src/dag"
	"stepharbor/src/httpkit"
	"stepharbor/src/service"
	"stepharbor/src/workflow"
)

// External agents can submit typed computations or a single proof recipe.
// Raw propositions remain trusted operator input. Agents submit closed typed
// expressions compiled by the audited mathematical grammar.
type MathProofInput struct {
	Equality    *Equality
	Proposition *Proposition
	Goal        string // reviewed conjunction subtree ID, or empty for root
	Path        string
	LocalGoal   bool // derive a closed arithmetic lemma from one unfinished DAG parent
}
type MathJob struct {
	Operation string
	Compute   *sage.Request
	Proof     *MathProofInput
	Result    *MathResult `json:",omitempty"` // internal checkpoint only
}
type MathResult struct {
	ProofStatus string
	Compute     *sage.Receipt
	Proof       *Receipt
	Statement   string
	ProofDepth  int    `json:",omitempty"`
	ProofPath   string `json:",omitempty"`
	LocalLemma  string `json:",omitempty"`
}

type mathTools struct {
	config         Config
	sage           *sage.Client
	check          verifier
	project        *lean.Project
	memoryIdentity string
	maxNodes       int
}

func (t mathTools) statement(e *Equality, p *Proposition, goalID string) (string, error) {
	if p != nil {
		if e != nil || goalID != "" {
			return "", service.InputError("choose exactly one of Equality, Proposition or Goal")
		}
		statement, err := compileProposition(*p)
		if err != nil {
			return "", service.InputError("invalid Proposition: " + err.Error())
		}
		return statement, nil
	}
	statement := t.config.Statement
	if goalID != "" {
		if e != nil {
			return "", service.InputError("choose either Equality or Goal, not both")
		}
		statement = reviewedGoals(statement)[goalID]
		if statement == "" {
			return "", service.InputError("unknown Goal; consult ReviewedGoals in math-proof-catalog")
		}
	}
	if e != nil {
		if e.Path != "" {
			return "", service.InputError("use the top-level Path, not Equality.Path")
		}
		var err error
		statement, _, err = inspectEquality(*e)
		if err != nil {
			return "", service.InputError("invalid Equality: use Nat, Int or ZMod with a modulus 2..257; Left and Right must use the bounded grammar in math-proof-catalog and contain x or y")
		}
	}
	if statement == "" {
		return "", service.InputError("supply Equality or Proposition, or configure a reviewed theorem on the server")
	}
	return statement, nil
}

func (t mathTools) candidate(in MathProofInput, negative bool) (Candidate, error) {
	if t.check == nil {
		return Candidate{}, service.InputError("Lean backend not configured on the server")
	}
	if in.Path == "copilot" && !t.config.Copilot {
		return Candidate{}, service.InputError("Copilot not enabled on the server")
	}
	if in.LocalGoal {
		if negative || in.Equality != nil || in.Proposition != nil || in.Goal != "" || !initialPath(in.Path) {
			return Candidate{}, service.InputError("LocalGoal requires a positive initial recipe and one parent")
		}
		return Candidate{Path: in.Path, Target: "g"}, nil
	}
	if in.Path != "combine" && in.Path != "close-context" {
		if _, err := tacticPath(in.Path); err != nil {
			return Candidate{}, service.InputError("invalid Path; choose InitialPaths or Templates from math-proof-catalog")
		}
	}
	statement, err := t.statement(in.Equality, in.Proposition, in.Goal)
	if err != nil {
		return Candidate{}, err
	}
	c := Candidate{Statement: statement, Path: in.Path, Target: "g"}
	if negative {
		c.Statement, c.Target = negation(statement), "not"
	} else if in.Equality != nil {
		e := *in.Equality
		e.Path = in.Path
		c.Equality = &e
	}
	if c.Path == "combine" || c.Path == "close-context" {
		return c, validateStatement(c.Statement)
	}
	_, err = source(c)
	return c, err
}

func (t mathTools) validate(j MathJob) error {
	if j.Result != nil {
		return service.InputError("caller cannot supply Result")
	}
	switch j.Operation {
	case "compute":
		if t.sage == nil {
			return service.InputError("Sage backend not configured on the server")
		}
		if j.Compute != nil && j.Proof == nil {
			if err := j.Compute.Validate(); err != nil {
				return service.InputError("invalid Compute.Operation or Args; consult math-catalog")
			}
			return nil
		}
	case "prove", "refute":
		if j.Compute == nil && j.Proof != nil {
			_, err := t.candidate(*j.Proof, j.Operation == "refute")
			return err
		}
	}
	return service.InputError("Operation must be compute, prove or refute, with exactly its matching Compute or Proof object")
}

func (t mathTools) execute(ctx context.Context, j MathJob, parents ...MathResult) (MathResult, error) {
	if err := t.validate(j); err != nil {
		return MathResult{}, err
	}
	ctx = t.config.parallelContext(ctx)
	if j.Operation == "compute" {
		r, err := t.sage.Run(ctx, *j.Compute)
		return MathResult{ProofStatus: "unverified", Compute: &r}, err
	}
	c, err := t.candidate(*j.Proof, j.Operation == "refute")
	if err != nil {
		return MathResult{}, err
	}
	depth := 1
	if j.Proof.LocalGoal {
		if len(parents) != 1 {
			return MathResult{}, fmt.Errorf("local lemma requires one unfinished parent")
		}
		_, stmt, err := localLemma(parents[0])
		if err != nil {
			return MathResult{}, err
		}
		c.Statement = stmt
	} else if c.Path == "close-context" {
		depth, err = resumeLocal(&c, parents)
		if err != nil {
			return MathResult{}, err
		}
	} else if c.Path == "combine" {
		depth, err = replayParents(&c, parents)
		if err != nil {
			return MathResult{}, err
		}
	} else if !initialPath(c.Path) {
		if _, fixed := proofTemplate(c.Path); !fixed {
			if err := continuationEvidence(c, parents); err != nil {
				return MathResult{}, err
			}
		}
	}
	r, err := checked(ctx, c, t.check, false)
	if err != nil {
		return MathResult{}, err
	}
	status := "unknown"
	if r.Status == "proved" {
		if j.Operation == "refute" {
			status = "refuted"
		} else {
			status = "proved"
		}
	} else if j.Operation == "prove" && r.Status == "refuted" && r.Counterexample != nil {
		status = "refuted"
	}
	statement := c.Statement
	if j.Operation == "refute" {
		statement, err = t.statement(j.Proof.Equality, j.Proof.Proposition, j.Proof.Goal)
		if err != nil {
			return MathResult{}, err
		}
	}
	if r.Status == "proved" && t.memoryIdentity != "" {
		if err := saveHints(ctx, t.config.DB, t.memoryIdentity, State{Findings: []Finding{{Candidate: c, Receipt: r}}}); err != nil {
			return MathResult{}, err
		}
	}
	if status == "unknown" && t.project != nil && r.Display != "" && r.GoalCount == 1 && depth == 1 && c.Path != "copilot" {
		if _, fixed := proofTemplate(c.Path); !fixed {
			body, ok := strings.CutPrefix(r.Source, header)
			if ok {
				body, ok = strings.CutSuffix(body, strings.TrimPrefix(footer, "\n"))
				if ok {
					goal, probeErr := resourceCall(ctx, "lean", func() (lean.ClosedGoal, error) { return t.project.ProbeGoal(ctx, header, body, 30*time.Second) })
					if ctx.Err() != nil {
						return MathResult{}, ctx.Err()
					}
					if probeErr == nil {
						r.SemanticGoal = &goal
					}
				}
			}
		}
	}
	out := MathResult{ProofStatus: status, Proof: &r, Statement: statement, ProofDepth: depth, ProofPath: c.Path}
	if _, stmt, err := localLemma(out); err == nil {
		out.LocalLemma = stmt
	}
	return out, nil
}

// A continuation can only use an actual successful parent node's unproved
// receipt for the exact prefix and polarity. Replaying the entire path in Lean
// checks the theorem again; the diagnostic fingerprint is not a proof.
func continuationEvidence(c Candidate, parents []MathResult) error {
	i := strings.LastIndex(c.Path, "/")
	if i < 0 {
		return fmt.Errorf("unsupported initial proof recipe")
	}
	prefix := c
	prefix.Path = c.Path[:i]
	if prefix.Equality != nil {
		e := *prefix.Equality
		e.Path = prefix.Path
		prefix.Equality = &e
	}
	src, err := source(prefix)
	if err != nil {
		return err
	}
	step := c.Path[i+1:]
	for _, p := range parents {
		r := p.Proof
		if r == nil || p.ProofStatus != "unknown" || r.Status != "unproved" || r.Display == "" || r.Source != src || r.SourceSHA256 != digest(src) {
			continue
		}
		if premiseTactic(step) == "" {
			return nil
		}
		for _, name := range r.Premises {
			if step == "apply:"+name || step == "exact:"+name {
				return nil
			}
		}
	}
	return fmt.Errorf("continuation requires matching unfinished parent and retrieved premise")
}

func (t mathTools) standalone(p MathProofInput, op string) error {
	if p.LocalGoal || p.Path == "close-context" {
		return service.InputError("contextual proofs require math-research DAG parents")
	}
	if err := t.validate(MathJob{Operation: op, Proof: &p}); err != nil {
		return err
	}
	if initialPath(p.Path) {
		return nil
	}
	if _, fixed := proofTemplate(p.Path); fixed {
		return nil
	}
	return service.InputError("continue proof using math-research and a verified parent node")
}

type MathMemoryInput struct {
	Equality    *Equality
	Proposition *Proposition
	Goal        string
	Negative    bool
}

func (t mathTools) memory(ctx context.Context, p MathMemoryInput) ([]Hint, error) {
	stmt, err := t.statement(p.Equality, p.Proposition, p.Goal)
	if err != nil {
		return nil, err
	}
	if p.Negative {
		stmt = negation(stmt)
	}
	hints, err := loadHints(ctx, t.config.DB, t.memoryIdentity, &goal{ID: "g", Statement: stmt})
	if err != nil {
		return nil, err
	}
	var proved []Hint
	for _, h := range hints {
		if h.Proved && h.Statement == stmt {
			proved = append(proved, h)
		}
	}
	return proved, nil
}

// Examples are capability inputs, not the surrounding MCP submit_run arguments.
func mathInputExamples() map[string]any {
	equality := map[string]any{"Domain": "Nat", "Left": "x+0", "Right": "x"}
	falseEquality := map[string]any{"Domain": "Nat", "Left": "x", "Right": "0"}
	proof := map[string]any{"Path": "intro/simp", "Equality": equality}
	return map[string]any{
		"math-formalize": equality,
		"math-prove":     proof,
		"math-refute":    map[string]any{"Path": "witness-one", "Equality": falseEquality},
		"math-memory":    map[string]any{"Equality": equality},
		"math-research":  map[string]any{"Operation": "prove", "Proof": proof},
	}
}

// Accept the original flat equality format or a new typed proposition.
type MathFormalizeInput struct {
	Equality
	Proposition *Proposition
}

func formalizeMath(in MathFormalizeInput) (map[string]any, error) {
	if in.Proposition == nil {
		return formalizeEquality(in.Equality)
	}
	if in.Equality != (Equality{}) {
		return nil, service.InputError("choose either flat Equality fields or Proposition")
	}
	statement, err := compileProposition(*in.Proposition)
	if err != nil {
		return nil, service.InputError("invalid Proposition: " + err.Error())
	}
	return map[string]any{"Statement": statement, "StatementSHA256": digest(statement), "ProofStatus": "unverified", "Proposition": in.Proposition}, nil
}

// Formalize only typed data. The resulting proposition is not a proof.
func formalizeEquality(e Equality) (map[string]any, error) {
	if e.Path != "" {
		return nil, service.InputError("formalization accepts Equality data without Path")
	}
	statement, _, err := inspectEquality(e)
	if err != nil {
		return nil, service.InputError("invalid Equality; consult math-proof-catalog for the typed grammar")
	}
	return map[string]any{"Statement": statement, "StatementSHA256": digest(statement), "ProofStatus": "unverified", "Equality": e}, nil
}

func registerMath(app *stepharbor.App, t mathTools, identity string) (*service.Registry, error) {
	reg := service.NewRegistry()
	desc := func(name, description, schema string) service.Descriptor {
		return service.Descriptor{Name: name, Kind: "task", Description: description, InputSchema: json.RawMessage(schema)}
	}
	catalog, err := stepharbor.BindTask(app, "math-catalog", identity, func(context.Context, struct{}) (json.RawMessage, error) { return json.RawMessage(sage.Catalog()), nil })
	if err != nil {
		return nil, err
	}
	if err := service.RegisterHandle(reg, desc("math-catalog", "Return the exact Sage operation directory. Compute requires configured Sage.", "{\"type\":\"object\",\"additionalProperties\":false}"), catalog, func(struct{}) error { return nil }); err != nil {
		return nil, err
	}
	const computeSchema = `{"type":"object","additionalProperties":false,"required":["Operation","Args"],"properties":{"Operation":{"type":"string"},"Args":{"type":"array","items":{"type":"integer"},"maxItems":17}}}`
	const equalitySchema = `{"type":"object","additionalProperties":false,"required":["Domain","Left","Right"],"properties":{"Domain":{"enum":["Nat","Int","ZMod"]},"Modulus":{"type":"integer","minimum":2,"maximum":257},"Left":{"type":"string","maxLength":200},"Right":{"type":"string","maxLength":200}}}`
	const proofSchema = `{"type":"object","additionalProperties":false,"required":["Path"],"properties":{"Path":{"type":"string"},"LocalGoal":{"type":"boolean"},"Goal":{"type":"string","maxLength":4},"Equality":` + equalitySchema + `,"Proposition":` + propositionSchema + `}}`
	const formalizeSchema = `{"oneOf":[` + equalitySchema + `,{"type":"object","additionalProperties":false,"required":["Proposition"],"properties":{"Proposition":` + propositionSchema + `}}]}`
	if t.sage != nil {
		h, err := stepharbor.BindTask(app, "math-compute", identity, func(ctx context.Context, r sage.Request) (sage.Receipt, error) { return t.sage.Run(ctx, r) })
		if err != nil {
			return nil, err
		}
		if err := service.RegisterHandle(reg, desc("math-compute", "Bounded exact Sage computation; obtain operation directory using math-catalog.", computeSchema), h, func(r sage.Request) error {
			if err := r.Validate(); err != nil {
				return service.InputError("invalid Operation or Args; consult math-catalog")
			}
			return nil
		}); err != nil {
			return nil, err
		}
	}
	if t.check != nil {
		formalizer, err := stepharbor.BindTask(app, "math-formalize", identity, func(_ context.Context, in MathFormalizeInput) (map[string]any, error) {
			return formalizeMath(in)
		})
		if err != nil {
			return nil, err
		}
		if err := service.RegisterHandle(reg, desc("math-formalize", "Compile a typed equality or quantified mathematical proposition to exact Lean syntax and hash; unverified until proof succeeds.", formalizeSchema), formalizer, func(in MathFormalizeInput) error {
			_, err := formalizeMath(in)
			return err
		}); err != nil {
			return nil, err
		}
		proofCatalog, err := stepharbor.BindTask(app, "math-proof-catalog", identity, func(context.Context, struct{}) (map[string]any, error) {
			templates := []string{"induct-simp", "induct-omega", "cases-simp", "neg-omega", "witness-zero", "witness-one", "witness-neg-one", "witness-two-zero"}
			if t.config.Copilot {
				templates = append(templates, "copilot")
			}
			return map[string]any{"InitialPaths": initialPaths, "Actions": actions, "Templates": templates, "MaxPathSteps": 4, "Continuation": "math-research: append one action to an unfinished parent path; apply:name or exact:name must be retrieved from that parent", "MemoryEnabled": t.memoryIdentity != "", "ReviewedGoals": reviewedGoals(t.config.Statement), "ReviewedRootConfigured": t.config.Statement != "", "SageConfigured": t.sage != nil, "EqualityGrammar": "Domain: Nat or Int, or ZMod with Modulus 2..257; expressions use x, y (at least one variable), integer literals 0..1000, +, -, *, parentheses and pow(base, exponent 0..8); no raw Lean source", "Examples": mathInputExamples(), "PropositionGrammar": propositionGrammar(), "PremiseDiscovery": "Submit math-prove with Path=intros (or intro) for the exact Proposition. If Lean leaves goals, its native find query returns bounded Mathlib premise names in Proof.Premises. Use math-research with the unfinished parent receipt and append apply:name or exact:name; Lean checks the complete proof again. An empty list is not evidence of impossibility.", "PropositionExample": map[string]any{"Path": "intros/simp", "Proposition": Proposition{Expression: "forall(p,Group,eq(add(p,zero()),p))"}}, "FiniteCyclicExample": map[string]any{"Path": "decide", "Equality": map[string]any{"Domain": "ZMod", "Modulus": 7, "Left": "2*(4*x)", "Right": "x"}}, "Composition": "math-research only: Path=combine, depends_on 1..4 certified positive proofs; replay complete proofs in fresh Lean process", "MaxLemmaDepth": maxLemmaDepth, "MaxLemmaParents": maxLemmaParents, "LocalContext": "math-research: LocalGoal=true with one unfinished parent exposing LocalLemma; then Path=close-context with that parent and its proved lemma, target the exact original proposition. One semantic goal abstracted by Lean; only propositions accepted by the reviewed syntax gate can be replayed."}, nil
		})
		if err != nil {
			return nil, err
		}
		if err = service.RegisterHandle(reg, desc("math-proof-catalog", "Discover proof actions, templates and continuation rules.", `{"type":"object","additionalProperties":false}`), proofCatalog, func(struct{}) error { return nil }); err != nil {
			return nil, err
		}
		if t.memoryIdentity != "" {
			h, err := stepharbor.BindTask(app, "math-memory", identity, t.memory)
			if err != nil {
				return nil, err
			}
			const memorySchema = `{"type":"object","additionalProperties":false,"properties":{"Negative":{"type":"boolean"},"Goal":{"type":"string","maxLength":4},"Equality":` + equalitySchema + `,"Proposition":` + propositionSchema + `}}`
			if err = service.RegisterHandle(reg, desc("math-memory", "Retrieve previously verified initial proof recipes for the exact proposition and Lean project. Advisory; replay required.", memorySchema), h, func(p MathMemoryInput) error { _, err := t.statement(p.Equality, p.Proposition, p.Goal); return err }); err != nil {
				return nil, err
			}
		}
		for _, op := range []string{"prove", "refute"} {
			h, err := stepharbor.BindTask(app, "math-"+op, identity, func(ctx context.Context, p MathProofInput) (MathResult, error) {
				return t.execute(ctx, MathJob{Operation: op, Proof: &p})
			})
			if err != nil {
				return nil, err
			}
			if err := service.RegisterHandle(reg, desc("math-"+op, "Check one initial proof recipe. Returns diagnostic goal displays and Mathlib premise names when available. Failure is unknown, never a refutation.", proofSchema), h, func(p MathProofInput) error { return t.standalone(p, op) }); err != nil {
				return nil, err
			}
		}
	}
	plan, err := workflow.Flow("math-tool-node", identity, func(task dag.Task[MathJob, MathResult]) MathResult {
		if task.Input.Result == nil {
			return MathResult{}
		}
		return *task.Input.Result
	}, workflow.Transform("execute", func(ctx context.Context, task dag.Task[MathJob, MathResult]) (dag.Task[MathJob, MathResult], error) {
		parents := make([]MathResult, 0, len(task.Parents))
		for _, parent := range task.Parents {
			parents = append(parents, parent.Value)
		}
		r, err := t.execute(ctx, task.Input, parents...)
		if err != nil {
			return task, err
		}
		task.Input.Result = &r
		return task, nil
	}))
	if err != nil {
		return nil, err
	}
	maxNodes := t.maxNodes
	if maxNodes == 0 {
		maxNodes = 24
	}
	limits := dag.Limits{MaxNodes: maxNodes, MaxParallel: max(1, t.config.Workers)}
	h, err := stepharbor.BindDAG(app, "math-research", identity, limits, plan)
	if err != nil {
		return nil, err
	}
	schema := fmt.Sprintf(`{"type":"object","additionalProperties":false,"required":["Operation"],"properties":{"Operation":{"enum":["compute","prove","refute"]},"Compute":%s,"Proof":%s}}`, computeSchema, proofSchema)
	err = service.RegisterGraph(reg, service.Descriptor{Name: "math-research", Description: "External agent-directed graph of bounded mathematical computations and proof attempts. Append after inspecting get_partial_result; proof continuations require a matching unfinished parent receipt; Path=combine replays 1..4 proved lemma parents, with bounded recursive depth. LocalGoal=true derives one bounded native Lean lemma from an unfinished parent; close-context replays the original prefix and applies its proved lemma. Other dependencies enforce ordering, not automatic value substitution. Seal before reading final result. No LLM required.", InputSchema: json.RawMessage(schema), MaxNodes: limits.MaxNodes, MaxParallel: limits.MaxParallel}, h, t.validate)
	if err != nil {
		return nil, err
	}
	return reg, nil
}

func serveMathCapabilities(ctx context.Context, c Config, address, projectPath string, useSage, computeOnly bool, maxNodes int, token string) error {
	if !service.LoopbackAddress(address) || !service.ValidToken(token) {
		return fmt.Errorf("loopback address and STEPHARBOR_TOKEN required")
	}
	if maxNodes < 1 || maxNodes > 128 {
		return fmt.Errorf("math-max-nodes must be 1..128")
	}
	t := mathTools{config: c, maxNodes: maxNodes}
	identity := fmt.Sprintf("tools-v7/%d/%d", maxNodes, c.Workers)
	if useSage {
		client, err := sage.Open(ctx, "sage")
		if err != nil {
			return err
		}
		t.sage = client
		identity += "/" + client.Identity()
	}
	// A prepared Lean project is optional for compute-only mode.
	if computeOnly && (!useSage || c.Statement != "" || c.Copilot) {
		return fmt.Errorf("compute-only requires Sage and excludes proof settings")
	}
	if !computeOnly {
		if c.Statement != "" {
			if err := validateStatement(c.Statement); err != nil {
				return err
			}
		}
		project, err := lean.OpenProject(projectPath)
		if err != nil {
			return err
		}
		if c.Copilot {
			if err := validateCopilotProject(project); err != nil {
				return err
			}
		}
		t.check = verify(project, false)
		t.project = project
		t.memoryIdentity = project.Identity
		identity += "/" + project.Identity + "/" + digest(c.Statement) + fmt.Sprint(c.Copilot)
	}
	app, err := stepharbor.Open(ctx, c.graphConfig())
	if err != nil {
		return err
	}
	defer app.Close()
	reg, err := registerMath(app, t, digest(identity))
	if err != nil {
		return err
	}
	handler, err := service.Handler(reg, token)
	if err != nil {
		return err
	}
	if err := app.Start(ctx); err != nil {
		return err
	}
	log.Printf("Math service listening on %s; external agent controls research graph", address)
	return httpkit.Serve(ctx, address, handler)
}
