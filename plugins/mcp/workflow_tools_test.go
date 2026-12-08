package main

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	workflowplugin "github.com/liangyt123/stepharbor/plugins/workflow"
	"github.com/liangyt123/stepharbor/src/service/wire"
)

type workflowToolCaller struct {
	requests []wire.Request
}

func (c *workflowToolCaller) Call(_ context.Context, request wire.Request) (wire.Response, error) {
	c.requests = append(c.requests, request)
	switch request.Operation {
	case "describe":
		return wire.Response{Data: wire.Descriptor{
			Name: "workflow-runtime", BindingID: "binding-123", Kind: "dag",
			MaxNodes: 100, MaxParallel: 4,
		}}, nil
	case "validate":
		return wire.Response{Data: map[string]any{"valid": true}}, nil
	case "submit":
		return wire.Response{Data: map[string]any{"accepted": true, "run_id": request.RunID}}, nil
	default:
		return wire.Failure("unexpected", "unexpected test operation"), nil
	}
}

func TestMCPWorkflowDefinitionTools(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	store, err := workflowplugin.OpenFileStore(filepath.Join(t.TempDir(), "definitions"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	caller := &workflowToolCaller{}
	server := newServer(caller, store)
	serverTransport, clientTransport := mcp.NewInMemoryTransports()
	serverSession, err := server.Connect(ctx, serverTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer serverSession.Close()
	clientSession, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil).Connect(ctx, clientTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer clientSession.Close()

	tools, err := clientSession.ListTools(ctx, nil)
	if err != nil || len(tools.Tools) != 19 {
		t.Fatalf("tools=%v err=%v", tools, err)
	}
	call := func(name string, args map[string]any, failed bool) *mcp.CallToolResult {
		t.Helper()
		result, err := clientSession.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
		if err != nil || result.IsError != failed {
			t.Fatalf("call %s: result=%v err=%v", name, result, err)
		}
		return result
	}
	definition := map[string]any{
		"id": "game-production", "version": "1",
		"nodes": []any{
			map[string]any{
				"id": "design", "capability": "game.design", "capability_version": "1",
				"input": map[string]any{"theme": "space cat"},
			},
			map[string]any{
				"id": "build", "capability": "game.build", "capability_version": "1",
				"input": map[string]any{"target": "pc"}, "depends_on": []string{"design"},
			},
		},
	}
	call("save_workflow_definition", map[string]any{"definition": definition}, false)
	call("save_workflow_definition", map[string]any{"definition": definition}, true)
	call("list_workflow_definitions", map[string]any{}, false)
	call("get_workflow_definition", map[string]any{"id": "game-production", "version": "1"}, false)

	compiled := call("compile_workflow_definition", map[string]any{
		"capability": "workflow-runtime", "definition_id": "game-production", "definition_version": "1",
	}, false)
	if len(compiled.Content) == 0 {
		t.Fatal("compile result missing")
	}
	call("validate_workflow_definition", map[string]any{
		"capability": "workflow-runtime", "definition_id": "game-production", "definition_version": "1",
	}, false)
	call("submit_workflow_definition", map[string]any{
		"capability": "workflow-runtime", "run_id": "game-run-001",
		"definition_id": "game-production", "definition_version": "1",
	}, false)

	if len(caller.requests) != 6 {
		t.Fatalf("service requests=%+v", caller.requests)
	}
	last := caller.requests[len(caller.requests)-1]
	if last.Operation != "submit" || last.RunID != "game-run-001" ||
		last.BindingID != "binding-123" || len(last.Nodes) != 2 ||
		last.Nodes[1].DependsOn[0] != "design" {
		t.Fatalf("submitted request=%+v", last)
	}
}
