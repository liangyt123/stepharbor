package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"

	"stepharbor"
	"stepharbor/plugins/lean"
	"stepharbor/plugins/sage"
	"stepharbor/src/dag"
	"stepharbor/src/httpkit"
	"stepharbor/src/service"
	"stepharbor/src/workflow"
)

// External agents can submit typed computations or a single proof recipe.
// A general proposition is read from a trusted operator file, never from
// unreviewed MCP input. Typed arithmetic has a separate audited grammar.
type MathProofInput struct {
	Equality *Equality
	Path     string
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
}

type mathTools struct {
	config Config
	sage   *sage.Client
	check  verifier
}

func (t mathTools) candidate(in MathProofInput, negative bool) (Candidate, error) {
	if t.check == nil {
		return Candidate{}, fmt.Errorf("Lean capability not configured")
	}
	if !initialPath(in.Path) && !(in.Path == "copilot" && t.config.Copilot) {
		return Candidate{}, fmt.Errorf("unsupported proof recipe")
	}
	statement := t.config.Statement
	if in.Equality != nil {
		if in.Equality.Path != "" {
			return Candidate{}, fmt.Errorf("use the top-level Path")
		}
		var err error
		statement, _, err = inspectEquality(*in.Equality)
		if err != nil {
			return Candidate{}, err
		}
	}
	if statement == "" {
		return Candidate{}, fmt.Errorf("supply typed arithmetic or configure a reviewed theorem")
	}
	c := Candidate{Statement: statement, Path: in.Path, Target: "g"}
	if negative {
		c.Statement, c.Target = negation(statement), "not"
	} else if in.Equality != nil {
		e := *in.Equality
		e.Path = in.Path
		c.Equality = &e
	}
	_, err := source(c)
	return c, err
}

func (t mathTools) validate(j MathJob) error {
	if j.Result != nil {
		return fmt.Errorf("caller cannot supply a result")
	}
	switch j.Operation {
	case "compute":
		if t.sage != nil && j.Compute != nil && j.Proof == nil {
			return j.Compute.Validate()
		}
	case "prove", "refute":
		if j.Compute == nil && j.Proof != nil {
			_, err := t.candidate(*j.Proof, j.Operation == "refute")
			return err
		}
	}
	return fmt.Errorf("unavailable operation or invalid arguments")
}

func (t mathTools) execute(ctx context.Context, j MathJob) (MathResult, error) {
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
		statement = t.config.Statement
		if j.Proof.Equality != nil {
			statement, _, _ = inspectEquality(*j.Proof.Equality)
		}
	}
	return MathResult{ProofStatus: status, Proof: &r, Statement: statement}, nil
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
	const proofSchema = `{"type":"object","additionalProperties":false,"required":["Path"],"properties":{"Path":{"type":"string"},"Equality":{"type":"object","additionalProperties":false,"required":["Domain","Left","Right"],"properties":{"Domain":{"enum":["Nat","Int"]},"Left":{"type":"string","maxLength":200},"Right":{"type":"string","maxLength":200}}}}}`
	if t.sage != nil {
		h, err := stepharbor.BindTask(app, "math-compute", identity, func(ctx context.Context, r sage.Request) (sage.Receipt, error) { return t.sage.Run(ctx, r) })
		if err != nil {
			return nil, err
		}
		if err := service.RegisterHandle(reg, desc("math-compute", "Bounded exact Sage computation; obtain operation directory using math-catalog.", computeSchema), h, func(r sage.Request) error { return r.Validate() }); err != nil {
			return nil, err
		}
	}
	if t.check != nil {
		for _, op := range []string{"prove", "refute"} {
			h, err := stepharbor.BindTask(app, "math-"+op, identity, func(ctx context.Context, p MathProofInput) (MathResult, error) {
				return t.execute(ctx, MathJob{Operation: op, Proof: &p})
			})
			if err != nil {
				return nil, err
			}
			if err := service.RegisterHandle(reg, desc("math-"+op, "Check one fixed proof recipe against typed arithmetic or the operator-reviewed theorem. Failure is unknown, never a refutation.", proofSchema), h, func(p MathProofInput) error { return t.validate(MathJob{Operation: op, Proof: &p}) }); err != nil {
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
		r, err := t.execute(ctx, task.Input)
		if err != nil {
			return task, err
		}
		task.Input.Result = &r
		return task, nil
	}))
	if err != nil {
		return nil, err
	}
	limits := dag.Limits{MaxNodes: 24, MaxParallel: max(1, t.config.Workers)}
	h, err := stepharbor.BindDAG(app, "math-research", identity, limits, plan)
	if err != nil {
		return nil, err
	}
	schema := fmt.Sprintf(`{"type":"object","additionalProperties":false,"required":["Operation"],"properties":{"Operation":{"enum":["compute","prove","refute"]},"Compute":%s,"Proof":%s}}`, computeSchema, proofSchema)
	err = service.RegisterGraph(reg, service.Descriptor{Name: "math-research", Description: "External agent-directed graph of bounded mathematical computations and proof attempts. Append after inspecting get_partial_result; dependencies enforce ordering, not automatic value substitution. Seal before reading final result. No LLM required.", InputSchema: json.RawMessage(schema), MaxNodes: limits.MaxNodes, MaxParallel: limits.MaxParallel}, h, t.validate)
	if err != nil {
		return nil, err
	}
	return reg, nil
}

func serveMathCapabilities(ctx context.Context, c Config, address, projectPath string, useSage, computeOnly bool, token string) error {
	if !service.LoopbackAddress(address) || !service.ValidToken(token) {
		return fmt.Errorf("loopback address and STEPHARBOR_TOKEN required")
	}
	t := mathTools{config: c}
	identity := "tools-v1"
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
