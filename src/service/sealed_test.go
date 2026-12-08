package service_test

import appstorage "github.com/liangyt123/stepharbor/plugins/storage/application"

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/liangyt123/stepharbor"
	recordcodec "github.com/liangyt123/stepharbor/plugins/codec/record"
	"github.com/liangyt123/stepharbor/src/dag"
	"github.com/liangyt123/stepharbor/src/service"
	"github.com/liangyt123/stepharbor/src/workflow"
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
	app, err := stepharbor.Open(ctx, stepharbor.Config{Storage: appstorage.SQLite(filepath.Join(t.TempDir(), "graph.db")), Workers: 2, RecordCodec: recordcodec.RecordOptions{}})
	must(err)
	defer app.Close()
	type task = dag.Task[int, int]
	plan, err := workflow.Flow(recordcodec.RecordOptions{}, "double-node", "1", func(t task) int { return t.Input }, workflow.Transform("double", func(_ context.Context, t task) (task, error) { t.Input *= 2; return t, nil }))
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
	response, err := c.Call(ctx, service.Request{Operation: "describe", Capability: "double"})
	must(err)
	rawDescriptor, err := json.Marshal(response.Data)
	must(err)
	var descriptor service.Descriptor
	must(json.Unmarshal(rawDescriptor, &descriptor))
	if response.Error != nil || descriptor.BindingID != h.RunID("service-binding") {
		t.Fatalf("unexpected binding: %+v", response)
	}
	inputs := []json.RawMessage{json.RawMessage("2"), json.RawMessage("3")}
	first, err := service.RunSealedGraph(ctx, c, descriptor, "call-1", inputs)
	must(err)
	if first.Fault != nil || first.Graph == nil || len(first.Graph.Values) != 2 {
		t.Fatalf("unexpected result %+v", first)
	}
	for _, v := range first.Graph.Values {
		if string(v) != "4" && string(v) != "6" {
			t.Fatal(string(v))
		}
	}
	again, err := service.RunSealedGraph(ctx, c, descriptor, "call-1", inputs)
	must(err)
	a, _ := json.Marshal(first)
	b, _ := json.Marshal(again)
	if string(a) != string(b) {
		t.Fatal("replay changed result")
	}
	inputs[0] = json.RawMessage("5")
	if _, err := service.RunSealedGraph(ctx, c, descriptor, "call-1", inputs); err == nil || !strings.Contains(err.Error(), "identity conflict") {
		t.Fatalf("expected conflict: %v", err)
	}
	invalid, err := service.RunSealedGraph(ctx, c, descriptor, "invalid", []json.RawMessage{json.RawMessage(`"not an integer"`)})
	must(err)
	if invalid.Graph != nil || invalid.Fault == nil || invalid.Fault.Code != "invalid_input" {
		t.Fatalf("invalid input: %+v", invalid)
	}
	stale := descriptor
	stale.BindingID = strings.Repeat("0", 64)
	for _, op := range []string{"status", "submit", "result"} {
		response, err := c.Call(ctx, service.Request{Operation: op, Capability: "double", BindingID: stale.BindingID, RunID: "never-submit", Nodes: []service.Node{{ID: "n", Input: json.RawMessage("4")}}})
		must(err)
		if response.Error == nil || response.Error.Code != "binding_changed" {
			t.Fatalf("stale binding %s: %+v", op, response)
		}
	}
	if _, err := service.RunSealedGraph(ctx, c, stale, "stale", inputs); err == nil || !strings.Contains(err.Error(), "binding_changed") {
		t.Fatalf("stale graph binding: %v", err)
	}
	if _, err := service.RunSealedGraph(context.Background(), c, descriptor, "unbounded", inputs); err == nil {
		t.Fatal("accepted unbounded wait")
	}
}
