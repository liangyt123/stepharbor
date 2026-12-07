package main

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"stepharbor"
	"stepharbor/src/service"
)

func TestMathServiceUsesRegisteredDurableCapabilities(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	c := Config{DB: filepath.Join(t.TempDir(), "math.db"), Statement: "True", Workers: 2}
	if err := c.prepareParallel(); err != nil {
		t.Fatal(err)
	}
	app, err := stepharbor.Open(ctx, c.graphConfig())
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	check := func(_ context.Context, c Candidate) (Receipt, error) {
		src, err := source(c)
		if err != nil {
			return Receipt{}, err
		}
		status := "unproved"
		if c.Statement == "True" && (c.Path == "decide" || c.Path == "intro/exact:True.intro") {
			status = "proved"
		}
		if c.Statement == "¬ (∀ x : Nat, x = (0 : Nat))" && c.Path == "witness-one" {
			status = "proved"
		}
		r := Receipt{Status: status, Source: src, SourceSHA256: digest(src)}
		if c.Path == "intro" {
			r.Display = "fixture"
			r.Premises = []string{"True.intro"}
			r.Goals = []GoalDisplay{{Target: "True"}}
		}
		return r, nil
	}
	reg, err := registerMath(app, mathTools{config: c, check: check, memoryIdentity: "fixture-lean", maxNodes: 4}, "fixture")
	if err != nil {
		t.Fatal(err)
	}
	if err = app.Start(ctx); err != nil {
		t.Fatal(err)
	}
	token := strings.Repeat("x", 32)
	handler, err := service.Handler(reg, token)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(handler)
	defer server.Close()
	client, err := service.NewClient(server.URL, token)
	if err != nil {
		t.Fatal(err)
	}
	call := func(req service.Request) service.Response {
		t.Helper()
		r, err := client.Call(ctx, req)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	require := func(r service.Response, code string) {
		t.Helper()
		if code == "" && r.Error != nil || code != "" && (r.Error == nil || r.Error.Code != code) {
			t.Fatalf("response=%+v want=%s", r, code)
		}
	}
	require(call(service.Request{Operation: "list"}), "")
	for name, example := range mathInputExamples() {
		raw, err := json.Marshal(example)
		if err != nil {
			t.Fatal(err)
		}
		req := service.Request{Operation: "validate", Capability: name, Input: raw}
		if name == "math-research" {
			req.Input = nil
			req.Nodes = []service.Node{{ID: "example", Input: raw}}
		}
		require(call(req), "")
	}
	for _, tc := range []struct {
		input, message string
	}{
		{`{"Path":"decide","Statement":"True"}`, "invalid JSON or argument types"},
		{`{"Path":"sorry"}`, "invalid Path"},
		{`{"Path":"decide","Goal":"bad"}`, "unknown Goal"},
		{`{"Path":"decide","Equality":{"Domain":"Bad","Left":"1","Right":"1"}}`, "invalid Equality"},
	} {
		r := call(service.Request{Operation: "validate", Capability: "math-prove", Input: json.RawMessage(tc.input)})
		require(r, "invalid_input")
		if !strings.Contains(r.Error.Message, tc.message) {
			t.Fatalf("diagnostic=%q want=%q", r.Error.Message, tc.message)
		}
	}
	r := call(service.Request{Operation: "validate", Capability: "math-research", Nodes: []service.Node{{ID: "bad", Input: json.RawMessage(`{"Operation":"compute","Compute":{"Operation":"gcd","Args":[1,2]}}`)}}})
	require(r, "invalid_input")
	if !strings.Contains(r.Error.Message, "Sage backend not configured") || !strings.Contains(r.Error.Message, "bad") {
		t.Fatalf("missing graph diagnostic: %+v", r.Error)
	}
	require(call(service.Request{Operation: "describe", Capability: "math-research"}), "")
	require(call(service.Request{Operation: "validate", Capability: "math-prove", Input: json.RawMessage(`{"Path":"decide","Equality":{"Domain":"ZMod","Modulus":7,"Left":"2*(4*x)","Right":"x"}}`)}), "")
	require(call(service.Request{Operation: "validate", Capability: "math-prove", Input: json.RawMessage(`{"Path":"intros/simp","Proposition":{"Expression":"forall(p,Group,eq(add(p,zero()),p))"}}`)}), "")
	require(call(service.Request{Operation: "validate", Capability: "math-refute", Input: json.RawMessage(`{"Path":"decide","Proposition":{"Expression":"forall(x,ZMod,exists(y,ZMod,eq(mul(residue(2),y),x)))","Modulus":8}}`)}), "")
	require(call(service.Request{Operation: "validate", Capability: "math-memory", Input: json.RawMessage(`{"Proposition":{"Expression":"truth()"}}`)}), "")
	require(call(service.Request{Operation: "validate", Capability: "math-prove", Input: json.RawMessage(`{"Path":"intros/simp","Proposition":{"Expression":"forall(w,Curve,forall(p,Point(w),eq(add(p,pointZero(w)),p)))","FiniteField":true}}`)}), "")
	require(call(service.Request{Operation: "validate", Capability: "math-prove", Input: json.RawMessage(`{"Path":"intros","Proposition":{"Expression":"forall(n,Nat,forall(x,ZModAt(n),eq(add(x,residueAt(n,nat(0))),x)))"}}`)}), "")
	require(call(service.Request{Operation: "validate", Capability: "math-research", Nodes: []service.Node{{ID: "group", Input: json.RawMessage(`{"Operation":"prove","Proof":{"Path":"intros/simp","Proposition":{"Expression":"forall(p,Group,eq(add(p,zero()),p))"}}}`)}}}), "")
	require(call(service.Request{Operation: "validate", Capability: "math-prove", Input: json.RawMessage(`{"Path":"decide","Proposition":{"Expression":"eq(x,x)"}}`)}), "invalid_input")
	require(call(service.Request{Operation: "submit", Capability: "math-formalize", RunID: "formalize-proposition", Input: json.RawMessage(`{"Proposition":{"Expression":"forall(p,Group,eq(add(p,zero()),p))"}}`)}), "")
	require(call(service.Request{Operation: "submit", Capability: "math-formalize", RunID: "formalize", Input: json.RawMessage(`{"Domain":"ZMod","Modulus":7,"Left":"2*(4*x)","Right":"x"}`)}), "")
	require(call(service.Request{Operation: "validate", Capability: "math-prove", Input: json.RawMessage(`{"Path":"sorry"}`)}), "invalid_input")
	require(call(service.Request{Operation: "validate", Capability: "math-prove", Input: json.RawMessage(`{"Path":"decide","Statement":"True"}`)}), "invalid_input")
	submit := service.Request{Operation: "submit", Capability: "math-prove", RunID: "proof", Input: json.RawMessage(`{"Path":"decide"}`)}
	require(call(submit), "")
	require(call(submit), "already_exists")
	await := func(capability, id string) string {
		t.Helper()
		for {
			r := call(service.Request{Operation: "result", Capability: capability, RunID: id})
			if r.Error == nil {
				raw, _ := json.Marshal(r.Data)
				return string(raw)
			}
			require(r, "not_ready")
			select {
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			case <-time.After(20 * time.Millisecond):
			}
		}
	}
	if got := await("math-formalize", "formalize-proposition"); !strings.Contains(got, "AddCommGroup") || !strings.Contains(got, `"ProofStatus":"unverified"`) {
		t.Fatal(got)
	}
	if got := await("math-formalize", "formalize"); !strings.Contains(got, `"ProofStatus":"unverified"`) || !strings.Contains(got, "ZMod 7") {
		t.Fatal(got)
	}
	if got := await("math-prove", "proof"); !strings.Contains(got, `"ProofStatus":"proved"`) {
		t.Fatal(got)
	}
	require(call(service.Request{Operation: "validate", Capability: "math-prove", Input: json.RawMessage(`{"Path":"intro/exact:True.intro"}`)}), "invalid_input")
	require(call(service.Request{Operation: "submit", Capability: "math-memory", RunID: "memory", Input: json.RawMessage(`{}`)}), "")
	if got := await("math-memory", "memory"); !strings.Contains(got, `"Path":"decide"`) {
		t.Fatal(got)
	}
	submit = service.Request{Operation: "submit", Capability: "math-refute", RunID: "negative", Input: json.RawMessage(`{"Path":"witness-one","Equality":{"Domain":"Nat","Left":"x","Right":"0"}}`)}
	require(call(submit), "")
	if got := await("math-refute", "negative"); !strings.Contains(got, `"ProofStatus":"refuted"`) {
		t.Fatal(got)
	}
	graph := service.Request{Operation: "create", Capability: "math-research", RunID: "study", Nodes: []service.Node{{ID: "a", Input: json.RawMessage(`{"Operation":"prove","Proof":{"Path":"decide"}}`)}}}
	require(call(graph), "")
	require(call(service.Request{Operation: "result", Capability: "math-research", RunID: "study"}), "not_ready")
	for {
		r := call(service.Request{Operation: "partial_result", Capability: "math-research", RunID: "study"})
		require(r, "")
		raw, _ := json.Marshal(r.Data)
		if strings.Contains(string(raw), `"ProofStatus":"proved"`) {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-time.After(20 * time.Millisecond):
		}
	}
	graph.Operation = "append"
	graph.Nodes = []service.Node{{ID: "b", Input: json.RawMessage(`{"Operation":"refute","Proof":{"Path":"decide"}}`), DependsOn: []string{"a"}}}
	require(call(graph), "")
	require(call(service.Request{Operation: "seal", Capability: "math-research", RunID: "study"}), "")
	if got := await("math-research", "study"); !strings.Contains(got, `"ProofStatus":"proved"`) || !strings.Contains(got, `"ProofStatus":"unknown"`) {
		t.Fatal(got)
	}
}

func TestGoalDisplaysAndContinuation(t *testing.T) {
	raw := "Proof.lean:5:2: error: unsolved goals\nx : Nat\n⊢ x = x\ncase second\n⊢ True\n"
	goals := displayedGoals(raw)
	if len(goals) != 2 || goals[0].Target != "x = x" || goals[1].Target != "True" || len(goals[0].Context) != 1 {
		t.Fatalf("%+v", goals)
	}
	if displayedGoals("unknown identifier") == nil {
	} else {
		t.Fatal("non-goal diagnostic accepted")
	}
	c := Candidate{Statement: "True", Target: "g", Path: "intro/exact:True.intro"}
	src, err := source(Candidate{Statement: "True", Path: "intro"})
	if err != nil {
		t.Fatal(err)
	}
	parent := MathResult{ProofStatus: "unknown", Proof: &Receipt{Status: "unproved", Display: "fixture", Source: src, SourceSHA256: digest(src), Premises: []string{"True.intro"}}}
	if err := continuationEvidence(c, []MathResult{parent}); err != nil {
		t.Fatal(err)
	}
	if continuationEvidence(c, nil) == nil {
		t.Fatal("missing parent accepted")
	}
	c.Path = "intro/exact:False.elim"
	if continuationEvidence(c, []MathResult{parent}) == nil {
		t.Fatal("unretrieved premise accepted")
	}
	c.Path = "intro/exact:True.intro"
	c.Statement = "False"
	if continuationEvidence(c, []MathResult{parent}) == nil {
		t.Fatal("wrong proposition accepted")
	}
}
