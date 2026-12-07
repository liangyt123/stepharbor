package service_test

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"stepharbor"
	"stepharbor/src/dag"
	"stepharbor/src/service"
	"stepharbor/src/workflow"
)

func TestRunSealedGraph(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	app, err := stepharbor.Open(ctx, stepharbor.Config{Storage: stepharbor.SQLite(filepath.Join(t.TempDir(), "graph.db")), Workers: 2})
	must(err)
	defer app.Close()
	type task = dag.Task[int, int]
	plan, err := workflow.Flow("double-node", "1", func(t task) int { return t.Input }, workflow.Transform("double", func(_ context.Context, t task) (task, error) { t.Input *= 2; return t, nil }))
	must(err)
	h, err := stepharbor.BindDAG(app, "double-graph", "1", dag.Limits{MaxNodes: 3, MaxParallel: 2}, plan)
	must(err)
	reg := service.NewRegistry()
	must(service.RegisterGraph(reg, service.Descriptor{Name: "double", Description: "double an integer", InputSchema: json.RawMessage(`{"type":"integer"}`), MaxNodes: 3, MaxParallel: 2}, h, func(int) error { return nil }))
	must(app.Start(ctx))
	token := strings.Repeat("x", 32)
	handler, err := service.Handler(reg, token)
	must(err)
	server := httptest.NewServer(handler)
	defer server.Close()
	c, err := service.NewClient(server.URL, token)
	must(err)
	inputs := []json.RawMessage{json.RawMessage("2"), json.RawMessage("3")}
	first, err := service.RunSealedGraph(ctx, c, "double", "call-1", inputs)
	must(err)
	if first.Fault != nil || first.Graph == nil || len(first.Graph.Values) != 2 {
		t.Fatalf("unexpected result %+v", first)
	}
	for _, v := range first.Graph.Values {
		if string(v) != "4" && string(v) != "6" {
			t.Fatal(string(v))
		}
	}
	again, err := service.RunSealedGraph(ctx, c, "double", "call-1", inputs)
	must(err)
	a, _ := json.Marshal(first)
	b, _ := json.Marshal(again)
	if string(a) != string(b) {
		t.Fatal("replay changed result")
	}
	inputs[0] = json.RawMessage("5")
	if _, err := service.RunSealedGraph(ctx, c, "double", "call-1", inputs); err == nil || !strings.Contains(err.Error(), "identity conflict") {
		t.Fatalf("expected conflict: %v", err)
	}
	invalid, err := service.RunSealedGraph(ctx, c, "double", "invalid", []json.RawMessage{json.RawMessage(`"not an integer"`)})
	must(err)
	if invalid.Graph != nil || invalid.Fault == nil || invalid.Fault.Code != "invalid_input" {
		t.Fatalf("invalid input: %+v", invalid)
	}
	if _, err := service.RunSealedGraph(context.Background(), c, "double", "unbounded", inputs); err == nil {
		t.Fatal("accepted unbounded wait")
	}
}
