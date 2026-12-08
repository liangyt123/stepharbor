package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	workflowplugin "github.com/liangyt123/stepharbor/plugins/workflow"
	"github.com/liangyt123/stepharbor/src/dag"
	"github.com/liangyt123/stepharbor/src/dag/model"
	"github.com/liangyt123/stepharbor/src/service/wire"
)

func addWorkflowTools(server *mcp.Server, client caller, store workflowplugin.Store) {
	if server == nil || client == nil || store == nil {
		return
	}
	add := func(name, description string, schema map[string]any, readOnly, destructive bool,
		handler func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error)) {
		server.AddTool(&mcp.Tool{
			Name: name, Description: description, InputSchema: schema,
			Annotations: &mcp.ToolAnnotations{ReadOnlyHint: readOnly, DestructiveHint: &destructive},
		}, handler)
	}
	add("save_workflow_definition", "Save an immutable versioned workflow definition.",
		objectSchema(map[string]any{"definition": workflowDefinitionSchema()}, "definition"), false, false,
		func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			var args struct {
				Definition json.RawMessage `json:"definition"`
			}
			if err := decodeWorkflowArgs(req, &args); err != nil {
				return output(wire.Failure("invalid_request", "invalid workflow definition arguments"))
			}
			definition, err := workflowplugin.DecodeDefinition(args.Definition)
			if err != nil {
				return output(wire.Failure("invalid_workflow", err.Error()))
			}
			if err := store.Save(ctx, definition); err != nil {
				if errors.Is(err, workflowplugin.ErrDefinitionExists) {
					return output(wire.Failure("version_exists", "workflow ID/version is immutable; save a new version"))
				}
				return output(wire.Failure("save_failed", "workflow definition could not be saved"))
			}
			compiled, _ := workflowplugin.Compile(definition, dag.Limits{MaxNodes: 1000, MaxParallel: 1000})
			return output(wire.Response{Data: map[string]any{
				"saved": true, "id": definition.ID, "version": definition.Version,
				"digest": compiled.Digest, "nodes": len(definition.Nodes),
			}})
		})

	add("list_workflow_definitions", "List saved workflow definition IDs and immutable versions.",
		objectSchema(map[string]any{"id": map[string]any{"type": "string", "pattern": "^[a-z0-9_-]{1,128}$"}}), true, false,
		func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			var args struct {
				ID string `json:"id,omitempty"`
			}
			if err := decodeWorkflowArgs(req, &args); err != nil {
				return output(wire.Failure("invalid_request", "invalid workflow lookup"))
			}
			items, err := store.List(ctx, args.ID)
			if err != nil {
				return output(wire.Failure("lookup_failed", "workflow definitions could not be listed"))
			}
			return output(wire.Response{Data: items})
		})

	add("get_workflow_definition", "Read one saved workflow definition version.",
		objectSchema(map[string]any{
			"id":                 workflowIDSchema(), "version": workflowVersionSchema(),
		}, "id", "version"), true, false,
		func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			var args struct {
				ID      string `json:"id"`
				Version string `json:"version"`
			}
			if err := decodeWorkflowArgs(req, &args); err != nil {
				return output(wire.Failure("invalid_request", "invalid workflow key"))
			}
			definition, err := store.Get(ctx, args.ID, args.Version)
			if err != nil {
				return output(wire.Failure("not_found", "workflow definition version not found"))
			}
			return output(wire.Response{Data: definition})
		})

	add("compile_workflow_definition", "Compile a saved definition into a preview of typed DAG nodes.",
		objectSchema(workflowTargetProperties(), "capability", "definition_id", "definition_version"), true, false,
		func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			var args workflowTarget
			if err := decodeWorkflowArgs(req, &args); err != nil {
				return output(wire.Failure("invalid_request", "invalid workflow compile arguments"))
			}
			descriptor, compiled, err := loadCompiledWorkflow(ctx, client, store, args)
			if err != nil {
				return output(wire.Failure("compile_failed", "workflow could not be compiled for the selected DAG capability"))
			}
			nodes, err := compiledWireNodes(compiled)
			if err != nil {
				return output(wire.Failure("compile_failed", "compiled workflow could not be encoded"))
			}
			return output(wire.Response{Data: map[string]any{
				"structural_valid": true, "capability_validation": "not_performed", "capability": args.Capability, "binding_id": descriptor.BindingID,
				"definition_id": compiled.DefinitionID, "definition_version": compiled.DefinitionVersion,
				"digest": compiled.Digest, "nodes": nodes,
			}})
		})

	add("validate_workflow_definition", "Compile a saved definition and validate every node against the registered StepHarbor DAG capability.",
		objectSchema(workflowTargetProperties(), "capability", "definition_id", "definition_version"), true, false,
		func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			var args workflowTarget
			if err := decodeWorkflowArgs(req, &args); err != nil {
				return output(wire.Failure("invalid_request", "invalid workflow validation arguments"))
			}
			descriptor, compiled, err := loadCompiledWorkflow(ctx, client, store, args)
			if err != nil {
				return output(wire.Failure("compile_failed", "workflow could not be compiled for the selected DAG capability"))
			}
			nodes, err := compiledWireNodes(compiled)
			if err != nil {
				return output(wire.Failure("compile_failed", "compiled workflow could not be encoded"))
			}
			response, err := client.Call(ctx, wire.Request{
				Operation: "validate", Capability: args.Capability,
				BindingID: descriptor.BindingID, Nodes: nodes,
			})
			if err != nil {
				return output(wire.Failure("transport_failed", "StepHarbor validation service unavailable"))
			}
			if response.Error != nil {
				return output(response)
			}
			return output(wire.Response{Data: map[string]any{
				"valid": true, "definition_id": compiled.DefinitionID,
				"definition_version": compiled.DefinitionVersion, "digest": compiled.Digest,
				"nodes": len(nodes), "binding_id": descriptor.BindingID,
			}})
		})

	submitProperties := workflowTargetProperties()
	submitProperties["run_id"] = workflowIDSchema()
	add("submit_workflow_definition", "Validate and submit a saved workflow definition as a durable StepHarbor DAG. Reconcile the same run ID after an ambiguous response.",
		objectSchema(submitProperties, "capability", "run_id", "definition_id", "definition_version"), false, true,
		func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			var args struct {
				Capability        string `json:"capability"`
				DefinitionID      string `json:"definition_id"`
				DefinitionVersion string `json:"definition_version"`
				RunID             string `json:"run_id"`
			}
			if err := decodeWorkflowArgs(req, &args); err != nil || !model.ValidID(args.RunID) {
				return output(wire.Failure("invalid_request", "invalid workflow submission arguments"))
			}
			descriptor, compiled, err := loadCompiledWorkflow(ctx, client, store, workflowTarget{Capability: args.Capability, DefinitionID: args.DefinitionID, DefinitionVersion: args.DefinitionVersion})
			if err != nil {
				return output(wire.Failure("compile_failed", "workflow could not be compiled for the selected DAG capability"))
			}
			nodes, err := compiledWireNodes(compiled)
			if err != nil {
				return output(wire.Failure("compile_failed", "compiled workflow could not be encoded"))
			}
			validated, err := client.Call(ctx, wire.Request{
				Operation: "validate", Capability: args.Capability,
				BindingID: descriptor.BindingID, Nodes: nodes,
			})
			if err != nil {
				return output(wire.Failure("transport_failed", "StepHarbor validation service unavailable"))
			}
			if validated.Error != nil {
				return output(validated)
			}
			submitted, err := client.Call(ctx, wire.Request{
				Operation: "submit", Capability: args.Capability, BindingID: descriptor.BindingID,
				RunID: args.RunID, Nodes: nodes,
			})
			if err != nil {
				return output(wire.Failure("transport_failed", "submission response interrupted; reconcile the same run ID before retry"))
			}
			if submitted.Error != nil {
				return output(submitted)
			}
			return output(wire.Response{Data: map[string]any{
				"accepted": true, "run_id": args.RunID, "capability": args.Capability,
				"binding_id": descriptor.BindingID, "definition_id": compiled.DefinitionID,
				"definition_version": compiled.DefinitionVersion, "digest": compiled.Digest,
				"nodes": len(nodes),
			}})
		})
}

type workflowTarget struct {
	Capability        string `json:"capability"`
	DefinitionID      string `json:"definition_id"`
	DefinitionVersion string `json:"definition_version"`
}

func workflowTargetProperties() map[string]any {
	return map[string]any{
		"capability":         map[string]any{"type": "string", "pattern": "^[a-z0-9_-]{1,128}$"},
		"definition_id":      workflowIDSchema(),
		"definition_version": workflowVersionSchema(),
	}
}

func workflowIDSchema() map[string]any {
	return map[string]any{"type": "string", "pattern": "^[a-z0-9_-]{1,128}$"}
}

func workflowVersionSchema() map[string]any {
	return map[string]any{"type": "string", "pattern": "^[A-Za-z0-9][A-Za-z0-9._+-]{0,63}$"}
}

func objectSchema(properties map[string]any, required ...string) map[string]any {
	schema := map[string]any{
		"type": "object", "additionalProperties": false, "properties": properties,
	}
	if len(required) != 0 {
		schema["required"] = required
	}
	return schema
}

func workflowDefinitionSchema() map[string]any {
	node := objectSchema(map[string]any{
		"id":                 workflowIDSchema(),
		"capability":         map[string]any{"type": "string", "pattern": "^[a-z][a-z0-9_-]*(\\.[a-z][a-z0-9_-]*)*$"},
		"capability_version": workflowVersionSchema(),
		"input":              map[string]any{"type": "object"},
		"depends_on":         map[string]any{"type": "array", "maxItems": 1000, "uniqueItems": true, "items": workflowIDSchema()},
	}, "id", "capability", "capability_version", "input")
	return objectSchema(map[string]any{
		"id":          workflowIDSchema(),
		"version":     workflowVersionSchema(),
		"description": map[string]any{"type": "string", "maxLength": 2048},
		"nodes":       map[string]any{"type": "array", "minItems": 1, "maxItems": 1000, "items": node},
	}, "id", "version", "nodes")
}

func decodeWorkflowArgs(req *mcp.CallToolRequest, destination any) error {
	if req == nil {
		return errors.New("invalid MCP arguments")
	}
	raw := req.Params.Arguments
	if len(raw) == 0 {
		raw = []byte("{}")
	}
	if len(raw) > wire.MaxRequest || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return errors.New("invalid or oversized MCP arguments")
	}
	return wire.Decode(bytes.NewReader(raw), destination)
}

func loadCompiledWorkflow(ctx context.Context, client caller, store workflowplugin.Store, args workflowTarget) (wire.Descriptor, workflowplugin.Compiled, error) {
	if !model.ValidID(args.Capability) {
		return wire.Descriptor{}, workflowplugin.Compiled{}, errors.New("invalid graph capability")
	}
	definition, err := store.Get(ctx, args.DefinitionID, args.DefinitionVersion)
	if err != nil {
		return wire.Descriptor{}, workflowplugin.Compiled{}, err
	}
	response, err := client.Call(ctx, wire.Request{Operation: "describe", Capability: args.Capability})
	if err != nil {
		return wire.Descriptor{}, workflowplugin.Compiled{}, err
	}
	if response.Error != nil {
		return wire.Descriptor{}, workflowplugin.Compiled{}, fmt.Errorf("describe capability: %s", response.Error.Code)
	}
	raw, err := json.Marshal(response.Data)
	if err != nil {
		return wire.Descriptor{}, workflowplugin.Compiled{}, err
	}
	var descriptor wire.Descriptor
	if err := json.Unmarshal(raw, &descriptor); err != nil || descriptor.Kind != "dag" || descriptor.BindingID == "" {
		return wire.Descriptor{}, workflowplugin.Compiled{}, errors.New("selected capability is not a registered DAG")
	}
	compiled, err := workflowplugin.Compile(definition, dag.Limits{
		MaxNodes: descriptor.MaxNodes, MaxParallel: descriptor.MaxParallel,
	})
	if err != nil {
		return wire.Descriptor{}, workflowplugin.Compiled{}, err
	}
	return descriptor, compiled, nil
}

func compiledWireNodes(compiled workflowplugin.Compiled) ([]wire.Node, error) {
	nodes := make([]wire.Node, 0, len(compiled.Nodes))
	for _, node := range compiled.Nodes {
		input, err := json.Marshal(node.Input)
		if err != nil {
			return nil, err
		}
		nodes = append(nodes, wire.Node{ID: node.ID, Input: input, DependsOn: append([]string(nil), node.DependsOn...)})
	}
	return nodes, nil
}
