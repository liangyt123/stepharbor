package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/liangyt123/stepharbor"
	"github.com/liangyt123/stepharbor/plugins/harness"
	"github.com/liangyt123/stepharbor/plugins/lean"
	"github.com/liangyt123/stepharbor/src/dag"
	"github.com/liangyt123/stepharbor/src/service"
	"github.com/liangyt123/stepharbor/src/service/wire"
)

func TestMathServiceUsesRegisteredDurableCapabilities(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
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
	tools := mathTools{config: c, check: check, memoryIdentity: "fixture-lean", maxNodes: 4}
	proposition := "∀ n : ℕ, n + 0 = n"
	if err := tools.validate(MathJob{Operation: "prove", Proof: &MathProofInput{Path: "simp", Proposition: &proposition}}); err == nil {
		t.Fatal("unconfigured native input accepted")
	}
	tools.native = func(_ context.Context, in lean.NativeInput) (lean.NativeResult, error) {
		result := lean.NativeResult{Status: "advisory", ProofStatus: "unverified", Statement: in.Statement, InputSHA256: digest(in.Statement)}
		if in.Operation == "prove" && in.Statement == "False" {
			result.Status = "unknown"
			return result, nil
		}
		if in.Operation != "formalize" {
			result.Status = "experimental"
			result.ReplayStatus = "matched"
			result.Polarity = in.Operation
			result.Recipe = in.Recipe
		}
		return result, nil
	}
	if image := os.Getenv("STEPHARBOR_NATIVE_LEAN_IMAGE"); image != "" {
		runner, err := lean.OpenNative(image)
		if err != nil {
			t.Fatal(err)
		}
		tools.native = runner.Run
	}
	// Admission and persisted execution must reject the same invalid jobs.
	for _, job := range []MathJob{
		{Operation: "prove"},
		{Operation: "compute"},
		{Operation: "prove", Proof: &MathProofInput{Path: "simp", Proposition: &proposition, Goal: "g"}},
	} {
		admission := tools.validate(job)
		_, execution := tools.execute(ctx, job)
		if admission == nil || execution == nil || admission.Error() != execution.Error() {
			t.Fatalf("inconsistent validation: admission=%v execution=%v", admission, execution)
		}
	}
	reg, err := registerMath(app, tools, "fixture")
	if err != nil {
		t.Fatal(err)
	}
	replacement, err := registerMath(app, tools, "fixture-replaced-backend")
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
	nextHandler, err := service.Handler(replacement, token)
	if err != nil {
		t.Fatal(err)
	}
	var swapped atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if swapped.Load() {
			nextHandler.ServeHTTP(w, r)
			return
		}
		handler.ServeHTTP(w, r)
	}))
	defer server.Close()
	client, err := wire.NewClient(server.URL, token)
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
	// Result is not a public input, even if the caller supplies null.
	for _, field := range []string{"Result", "result"} {
		for _, value := range []string{`null`, `{"ProofStatus":"proved"}`} {
			input := json.RawMessage(`{"Operation":"prove","Proof":{"Path":"decide"},"` + field + `":` + value + `}`)
			for _, op := range []string{"validate", "submit"} {
				require(call(service.Request{Operation: op, Capability: "math-research", RunID: "forged", Nodes: []service.Node{{ID: "bad", Input: input}}}), "invalid_input")
			}
		}
	}
	jobJSON, err := json.Marshal(MathJob{Operation: "prove", result: &MathResult{ProofStatus: "proved"}})
	if err != nil || strings.Contains(strings.ToLower(string(jobJSON)), "result") || strings.Contains(string(jobJSON), "proved") {
		t.Fatalf("terminal result leaked into input: %s %v", jobJSON, err)
	}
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
	discovered := call(service.Request{Operation: "describe", Capability: "math-research"})
	require(discovered, "")
	discoveryJSON, err := json.Marshal(discovered.Data)
	if err != nil || strings.Contains(string(discoveryJSON), `"Compute":`) || strings.Contains(string(discoveryJSON), `"enum":["compute"`) {
		t.Fatalf("unconfigured compute advertised: %s %v", discoveryJSON, err)
	}
	require(call(service.Request{Operation: "validate", Capability: "math-prove", Input: json.RawMessage(`{"Path":"decide","Equality":{"Domain":"ZMod","Modulus":7,"Left":"2*(4*x)","Right":"x"}}`)}), "")
	require(call(service.Request{Operation: "validate", Capability: "math-prove", Input: json.RawMessage(`{"Path":"simp","Proposition":"∀ n : ℕ, n + 0 = n"}`)}), "")
	require(call(service.Request{Operation: "validate", Capability: "math-refute", Input: json.RawMessage(`{"Path":"decide","Proposition":"(1 : ℕ) = 0"}`)}), "")
	require(call(service.Request{Operation: "validate", Capability: "math-memory", Input: json.RawMessage(`{"Proposition":"True"}`)}), "invalid_input")
	require(call(service.Request{Operation: "validate", Capability: "math-prove", Input: json.RawMessage(`{"Path":"simp","Proposition":{"Expression":"truth()"}}`)}), "invalid_input")
	require(call(service.Request{Operation: "validate", Capability: "math-prove", Input: json.RawMessage(`{"Path":"combine","Proposition":"True"}`)}), "invalid_input")
	require(call(service.Request{Operation: "validate", Capability: "math-prove", Input: json.RawMessage(`{"Path":"simp","Proposition":"True","Goal":"a"}`)}), "invalid_input")
	require(call(service.Request{Operation: "validate", Capability: "math-research", Nodes: []service.Node{{ID: "native", Input: json.RawMessage(`{"Operation":"prove","Proof":{"Path":"simp","Proposition":"∀ n : ℕ, n + 0 = n"}}`)}}}), "")
	require(call(service.Request{Operation: "submit", Capability: "math-formalize", RunID: "formalize-proposition", Input: json.RawMessage(`{"Proposition":"∀ n : ℕ, n + 0 = n"}`)}), "")
	require(call(service.Request{Operation: "submit", Capability: "math-prove", RunID: "native-proof", Input: json.RawMessage(`{"Path":"simp","Proposition":"∀ n : ℕ, n + 0 = n"}`)}), "")
	require(call(service.Request{Operation: "submit", Capability: "math-prove", RunID: "native-unknown", Input: json.RawMessage(`{"Path":"simp","Proposition":"False"}`)}), "")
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
	if got := await("math-formalize", "formalize-proposition"); !strings.Contains(got, `"ProofStatus":"unverified"`) || !strings.Contains(got, `"Native":`) {
		t.Fatal(got)
	}
	if got := await("math-prove", "native-proof"); !strings.Contains(got, `"ReplayStatus":"matched"`) || !strings.Contains(got, `"ProofStatus":"unverified"`) || strings.Contains(got, `"ProofStatus":"proved"`) {
		t.Fatal(got)
	}
	if got := await("math-prove", "native-unknown"); !strings.Contains(got, `"Status":"unknown"`) || !strings.Contains(got, `"ProofStatus":"unverified"`) || strings.Contains(got, `"ReplayStatus":"matched"`) {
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
	graph.Nodes = []service.Node{
		{ID: "b", Input: json.RawMessage(`{"Operation":"refute","Proof":{"Path":"decide"}}`), DependsOn: []string{"a"}},
		{ID: "native", Input: json.RawMessage(`{"Operation":"refute","Proof":{"Path":"decide","Proposition":"(1 : ℕ) = 0"}}`), DependsOn: []string{"a"}},
	}
	require(call(graph), "")
	require(call(service.Request{Operation: "seal", Capability: "math-research", RunID: "study"}), "")
	if got := await("math-research", "study"); !strings.Contains(got, `"ProofStatus":"proved"`) || !strings.Contains(got, `"ProofStatus":"unknown"`) || !strings.Contains(got, `"ReplayStatus":"matched"`) || !strings.Contains(got, `"ProofStatus":"unverified"`) {
		t.Fatal(got)
	}
	// Internal Harness and MCP use the same persisted service graph.
	discover := func() service.Descriptor {
		r := call(service.Request{Operation: "describe", Capability: "math-research"})
		require(r, "")
		raw, err := json.Marshal(r.Data)
		if err != nil {
			t.Fatal(err)
		}
		var d service.Descriptor
		if err := json.Unmarshal(raw, &d); err != nil || d.BindingID == "" {
			t.Fatalf("missing service binding: %+v %v", d, err)
		}
		return d
	}
	descriptor := discover()
	jobs := []json.RawMessage{json.RawMessage(`{"Operation":"prove","Proof":{"Path":"decide"}}`)}
	first, err := service.RunSealedGraph(ctx, client, descriptor, "agent-test:tool:1", jobs)
	raw, _ := json.Marshal(first)
	if err != nil || !strings.Contains(string(raw), `"ProofStatus":"proved"`) {
		t.Fatalf("harness tool result: %s %v", raw, err)
	}
	repeat, err := service.RunSealedGraph(ctx, client, descriptor, "agent-test:tool:1", jobs)
	againRaw, _ := json.Marshal(repeat)
	if err != nil || string(raw) != string(againRaw) {
		t.Fatalf("harness replay: %s %v", againRaw, err)
	}
	jobs[0] = json.RawMessage(`{"Operation":"refute","Proof":{"Path":"decide"}}`)
	if _, err := service.RunSealedGraph(ctx, client, descriptor, "agent-test:tool:1", jobs); err == nil || !strings.Contains(err.Error(), "identity conflict") {
		t.Fatalf("conflicting tool input: %v", err)
	}
	// Drive the actual Harness and existing model transport against the same
	// service. The provider fixture checks protocol behavior, not model quality.
	var modelCalls atomic.Int32
	modelServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request struct{ Messages []struct{ Content string } }
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil || len(request.Messages) != 1 {
			t.Error("invalid model request")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		proposal := harness.Action{Kind: "math-research", Input: `{"Jobs":[{"Operation":"prove","Proof":{"Path":"decide"}}]}`}
		if modelCalls.Add(1) > 1 {
			if !strings.Contains(request.Messages[0].Content, "ProofStatus") || !strings.Contains(request.Messages[0].Content, "proved") {
				t.Error("persisted proof evidence missing from model context")
			}
			proposal = harness.Action{Kind: "answer", Input: "Inspect the verified service evidence."}
		}
		raw, _ := json.Marshal(proposal)
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]string{"content": string(raw)}, "finish_reason": "stop"}}})
	}))
	defer modelServer.Close()
	agent := Config{DB: filepath.Join(t.TempDir(), "agent.db"), ID: "research", Provider: "openai-compatible", Endpoint: modelServer.URL, Model: "fixture", Workers: 1}
	if err := agent.prepareParallel(); err != nil {
		t.Fatal(err)
	}
	answer, err := runMathAgent(ctx, agent, "prove True", server.URL, token, 3)
	if err != nil || answer.Status != "completed" || answer.Turns != 2 || len(answer.History) != 1 || modelCalls.Load() != 2 {
		t.Fatalf("harness integration: %+v %v", answer, err)
	}
	agent.Resume = true
	again, err := runMathAgent(ctx, agent, "prove True", server.URL, token, 3)
	if err != nil || again.Answer != answer.Answer || modelCalls.Load() != 2 {
		t.Fatalf("harness resume: %+v %v", again, err)
	}
	swapped.Store(true)
	replaced := discover()
	if string(replaced.InputSchema) != string(descriptor.InputSchema) || replaced.BindingID == descriptor.BindingID {
		t.Fatal("expected identical schema but different backend binding")
	}
	if _, err := service.RunSealedGraph(ctx, client, descriptor, "agent-test:tool:1", jobs); err == nil || !strings.Contains(err.Error(), "binding_changed") {
		t.Fatalf("old graph binding accepted: %v", err)
	}
	if _, err := runMathAgent(ctx, agent, "prove True", server.URL, token, 3); err == nil || modelCalls.Load() != 2 {
		t.Fatalf("resume accepted changed backend: %v", err)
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
	if err := continuationEvidence(c, []dag.Parent[MathResult]{{Value: parent}}); err != nil {
		t.Fatal(err)
	}
	if continuationEvidence(c, nil) == nil {
		t.Fatal("missing parent accepted")
	}
	c.Path = "intro/exact:False.elim"
	if continuationEvidence(c, []dag.Parent[MathResult]{{Value: parent}}) == nil {
		t.Fatal("unretrieved premise accepted")
	}
	c.Path = "intro/exact:True.intro"
	c.Statement = "False"
	if continuationEvidence(c, []dag.Parent[MathResult]{{Value: parent}}) == nil {
		t.Fatal("wrong proposition accepted")
	}
}
