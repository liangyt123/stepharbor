package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	workflowplugin "github.com/liangyt123/stepharbor/plugins/workflow"
	"github.com/liangyt123/stepharbor/src/service/wire"
)

type caller interface {
	Call(context.Context, wire.Request) (wire.Response, error)
}

// All tool calls forward to the same authenticated service. Tool schemas
// describe only the allowed operation arguments, never arbitrary commands.
func newServer(client caller, stores ...workflowplugin.Store) *mcp.Server {
	server := mcp.NewServer(&mcp.Implementation{Name: "stepharbor", Version: "0.1.0"}, nil)
	for _, op := range []struct {
		name, description, operation          string
		capability, run, nodes, input, reason bool
		readOnly                              bool
	}{
		{name: "list_workflows", description: "List registered capabilities and schemas.", operation: "list", readOnly: true},
		{name: "describe_workflow", description: "Describe one registered capability.", operation: "describe", capability: true, readOnly: true},
		{name: "validate_graph", description: "Validate a new graph without submitting it.", operation: "validate", capability: true, nodes: true, readOnly: true},
		{name: "submit_workflow", description: "Submit a sealed graph. Reconcile the same run ID after ambiguous responses.", operation: "submit", capability: true, run: true, nodes: true},
		{name: "validate_input", description: "Validate typed input for a registered ordinary capability.", operation: "validate", capability: true, input: true, readOnly: true},
		{name: "submit_run", description: "Submit registered Task, Workflow, Search, Tree or FanOut input.", operation: "submit", capability: true, run: true, input: true},
		{name: "create_graph", description: "Create an open append-only graph.", operation: "create", capability: true, run: true, nodes: true},
		{name: "append_nodes", description: "Append distinct nodes depending only on earlier declarations.", operation: "append", capability: true, run: true, nodes: true},
		{name: "seal_graph", description: "Seal topology; no further append is allowed.", operation: "seal", capability: true, run: true},
		{name: "get_status", description: "Inspect persisted run state without waiting.", operation: "status", capability: true, run: true, readOnly: true},
		{name: "get_partial_result", description: "Read a graph snapshot and persisted successful node outputs without waiting or sealing. Use before appending evidence-driven nodes.", operation: "partial_result", capability: true, run: true, readOnly: true},
		{name: "get_result", description: "Read terminal results. For graphs inspect individual node statuses; not_ready means query status later.", operation: "result", capability: true, run: true, readOnly: true},
		{name: "cancel_run", description: "Cancel the run only with operator authorization. Does not undo external effects.", operation: "cancel", capability: true, run: true, reason: true},
	} {
		properties := map[string]any{}
		required := []string{}
		add := func(key string, schema any) {
			properties[key] = schema
			required = append(required, key)
		}
		id := map[string]any{"type": "string", "pattern": "^[a-z0-9_-]{1,128}$"}
		if op.capability {
			add("capability", id)
		}
		if op.run {
			add("run_id", id)
		}
		if op.nodes {
			add("nodes", map[string]any{"type": "array", "minItems": 1, "maxItems": 1000, "items": map[string]any{
				"type": "object", "additionalProperties": false, "required": []string{"id", "input"},
				"properties": map[string]any{"id": id, "input": map[string]any{}, "depends_on": map[string]any{"type": "array", "uniqueItems": true, "maxItems": 1000, "items": id}},
			}})
		}
		if op.input {
			add("input", map[string]any{})
		}
		if op.reason {
			add("reason", map[string]any{"type": "string", "minLength": 1, "maxLength": 2048})
		}
		destructive := op.operation == "cancel" || op.operation == "seal"
		server.AddTool(&mcp.Tool{
			Name: op.name, Description: op.description,
			InputSchema: map[string]any{"type": "object", "additionalProperties": false, "properties": properties, "required": required},
			Annotations: &mcp.ToolAnnotations{ReadOnlyHint: op.readOnly, DestructiveHint: &destructive},
		}, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			raw := req.Params.Arguments
			if len(raw) == 0 {
				raw = []byte("{}")
			}
			if len(raw) > wire.MaxRequest || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
				return output(wire.Failure("invalid_request", "invalid or oversized arguments"))
			}
			var keys map[string]json.RawMessage
			if err := wire.Decode(bytes.NewReader(raw), &keys); err != nil {
				return output(wire.Failure("invalid_request", "arguments must be a JSON object"))
			}
			for key := range keys {
				if _, allowed := properties[key]; !allowed {
					return output(wire.Failure("invalid_request", "unexpected argument"))
				}
			}
			for _, key := range required {
				if len(keys[key]) == 0 {
					return output(wire.Failure("invalid_request", fmt.Sprintf("missing %s", key)))
				}
			}
			var input wire.Request
			if err := wire.Decode(bytes.NewReader(raw), &input); err != nil {
				return output(wire.Failure("invalid_request", "invalid argument types"))
			}
			input.Operation = op.operation
			response, err := client.Call(ctx, input)
			if err != nil {
				return output(wire.Failure("transport_failed", "service unavailable or response interrupted; reconcile the same run ID before retry"))
			}
			return output(response)
		})
	}
	if len(stores) > 0 && stores[0] != nil {
		addWorkflowTools(server, client, stores[0])
	}
	return server
}

func output(response wire.Response) (*mcp.CallToolResult, error) {
	raw, err := json.Marshal(response)
	if err != nil || len(raw) > wire.MaxResponse {
		return nil, errors.New("stepharbor: invalid or oversized response")
	}
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: string(raw)}}, StructuredContent: json.RawMessage(raw), IsError: response.Error != nil}, nil
}
