package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/liangyt123/stepharbor/src/service/wire"
)

func TestMCPBridge(t *testing.T) {
	for _, mode := range []string{"stdio-contract", "http"} {
		t.Run(mode, func(t *testing.T) { exerciseMCPBridge(t, mode == "http") })
	}
}

func exerciseMCPBridge(t *testing.T, remote bool) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	token := strings.Repeat("a", 32)
	calls := make(chan wire.Request, 4)
	httpServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+token || r.URL.Path != "/v1/call" {
			w.WriteHeader(401)
			return
		}
		var req wire.Request
		if err := wire.Decode(r.Body, &req); err != nil {
			w.WriteHeader(400)
			return
		}
		calls <- req
		response := wire.Response{Data: map[string]any{"value": int64(9007199254740993)}}
		if req.Operation == "cancel" {
			response = wire.Failure("not_found", "graph not found")
		}
		_ = json.NewEncoder(w).Encode(response)
	}))
	defer httpServer.Close()
	client, err := wire.NewClient(httpServer.URL, token)
	if err != nil {
		t.Fatal(err)
	}
	server := newServer(client)
	var transport mcp.Transport
	if remote {
		remoteToken := strings.Repeat("b", 32)
		handler, err := remoteHandler(server, remoteToken, token)
		if err != nil {
			t.Fatal(err)
		}
		gateway := httptest.NewServer(handler)
		defer gateway.Close()
		transport = &mcp.StreamableClientTransport{Endpoint: gateway.URL + "/mcp", HTTPClient: &http.Client{Transport: bearerTransport{token: remoteToken}}}
	} else {
		st, ct := mcp.NewInMemoryTransports()
		ss, err := server.Connect(ctx, st, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer ss.Close()
		transport = ct
	}
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil).Connect(ctx, transport, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()
	tools, err := cs.ListTools(ctx, nil)
	if err != nil || len(tools.Tools) != 13 {
		t.Fatalf("list tools: %v, %v", tools, err)
	}
	call := func(name string, args map[string]any, failed bool) *mcp.CallToolResult {
		t.Helper()
		result, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
		if err != nil || result.IsError != failed {
			t.Fatalf("call %s: %v, %v", name, result, err)
		}
		return result
	}
	result := call("list_workflows", map[string]any{}, false)
	if !strings.Contains(result.Content[0].(*mcp.TextContent).Text, "9007199254740993") {
		t.Fatal("integer precision lost")
	}
	if req := <-calls; req.Operation != "list" {
		t.Fatal(req)
	}
	call("submit_workflow", map[string]any{"capability": "sum", "run_id": "graph", "nodes": []any{map[string]any{"id": "a", "input": 1}}}, false)
	if req := <-calls; req.Operation != "submit" || req.RunID != "graph" || len(req.Nodes) != 1 {
		t.Fatal(req)
	}
	call("submit_run", map[string]any{"capability": "double", "run_id": "task", "input": 21}, false)
	if req := <-calls; req.Operation != "submit" || req.RunID != "task" || string(req.Input) != "21" {
		t.Fatal(req)
	}
	call("get_partial_result", map[string]any{"capability": "sum", "run_id": "graph"}, false)
	if req := <-calls; req.Operation != "partial_result" || req.RunID != "graph" {
		t.Fatal(req)
	}
	call("cancel_run", map[string]any{"capability": "sum", "run_id": "graph", "reason": "operator requested"}, true)
	if req := <-calls; req.Operation != "cancel" {
		t.Fatal(req)
	}
	call("get_status", map[string]any{"capability": "sum", "run_id": "graph", "operation": "cancel"}, true)
	select {
	case req := <-calls:
		t.Fatalf("unvalidated arguments reached service: %+v", req)
	default:
	}
}
