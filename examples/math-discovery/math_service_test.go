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
		if c.Statement == "True" && c.Path == "decide" {
			status = "proved"
		}
		if c.Statement == "¬ (∀ x : Nat, x = (0 : Nat))" && c.Path == "witness-one" {
			status = "proved"
		}
		return Receipt{Status: status, Source: src, SourceSHA256: digest(src)}, nil
	}
	reg, err := registerMath(app, mathTools{config: c, check: check}, "fixture")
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
	require(call(service.Request{Operation: "describe", Capability: "math-research"}), "")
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
	if got := await("math-prove", "proof"); !strings.Contains(got, `"ProofStatus":"proved"`) {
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
