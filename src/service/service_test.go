package service_test

import appstorage "github.com/liangyt123/stepharbor/plugins/storage/application"

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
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

func TestRegisteredGraphService(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	app, err := stepharbor.Open(ctx, stepharbor.Config{Storage: appstorage.SQLite(filepath.Join(t.TempDir(), "agent.db")), Workers: 2, RecordCodec: recordcodec.RecordOptions{}})
	must(err)
	defer app.Close()
	type task = dag.Task[int, int]
	plan, err := workflow.Flow(recordcodec.RecordOptions{}, "node", "1", func(t task) int { return t.Input }, workflow.Transform("sum", func(_ context.Context, t task) (task, error) {
		for _, p := range t.Parents {
			t.Input += p.Value
		}
		return t, nil
	}))
	must(err)
	h, err := stepharbor.BindDAG(app, "agent-graph", "1", dag.Limits{MaxNodes: 4, MaxParallel: 2}, plan)
	must(err)
	registry := service.NewRegistry()
	must(service.RegisterGraph(registry, service.Descriptor{Name: "sum", Description: "sum", InputSchema: json.RawMessage(`{"type":"integer"}`), MaxNodes: 4, MaxParallel: 2}, h, func(n int) error {
		if n < 0 || n > 100 {
			return errors.New("invalid integer")
		}
		return nil
	}))
	must(app.Start(ctx))
	token := strings.Repeat("a", 32)
	handler, err := service.Handler(registry, token)
	must(err)
	server := httptest.NewServer(handler)
	defer server.Close()
	client, err := service.NewClient(server.URL, token)
	must(err)
	call := func(req service.Request) service.Response {
		t.Helper()
		r, err := client.Call(ctx, req)
		must(err)
		return r
	}
	want := func(r service.Response, code string) {
		t.Helper()
		if code == "" && r.Error != nil || code != "" && (r.Error == nil || r.Error.Code != code) {
			t.Fatalf("response=%+v want=%s", r, code)
		}
	}
	want(call(service.Request{Operation: "list"}), "")
	want(call(service.Request{Operation: "describe", Capability: "missing"}), "unknown_capability")
	node := func(id string, input string, parents ...string) service.Node {
		return service.Node{ID: id, Input: json.RawMessage(input), DependsOn: parents}
	}
	req := service.Request{Operation: "validate", Capability: "sum", RunID: "diamond", Nodes: []service.Node{node("a", "1"), node("b", "2", "a"), node("c", "3", "a"), node("d", "4", "b", "c")}}
	want(call(req), "")
	want(call(service.Request{Operation: "validate", Capability: "sum", Nodes: []service.Node{node("a", "1", "b")}}), "invalid_graph")
	want(call(service.Request{Operation: "validate", Capability: "sum", Nodes: []service.Node{node("a", "101")}}), "invalid_input")
	req.Operation = "submit"
	want(call(req), "")
	want(call(req), "already_exists")
	for {
		got := call(service.Request{Operation: "result", Capability: "sum", RunID: "diamond"})
		if got.Error == nil {
			values := got.Data.(map[string]any)["Values"].(map[string]any)
			if values["d"] != json.Number("11") {
				t.Fatal(values)
			}
			break
		}
		want(got, "not_ready")
		select {
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-time.After(20 * time.Millisecond):
		}
	}
	res, err := http.Post(server.URL+"/v1/call", "application/json", strings.NewReader(`{"operation":"list"}`))
	must(err)
	defer res.Body.Close()
	if res.StatusCode != 401 {
		t.Fatal(res.StatusCode)
	}
}
