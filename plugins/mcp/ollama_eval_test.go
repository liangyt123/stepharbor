package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/liangyt123/stepharbor/src/service/wire"
)

// This is an opt-in model evaluation, not a mock or a default CI test.
// Run only against the fresh disposable sum fixture installed by ai-smoke.
func TestOllamaAgent(t *testing.T) {
	model := os.Getenv("STEPHARBOR_EVAL_MODEL")
	binary := os.Getenv("STEPHARBOR_E2E_MCP")
	if model == "" || binary == "" {
		t.Skip("requires explicit local Ollama model and disposable installed service")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, binary)
	cmd.Stderr = os.Stderr
	session, err := mcp.NewClient(&mcp.Implementation{Name: "ollama-eval", Version: "1"}, nil).Connect(ctx, &mcp.CommandTransport{Command: cmd}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	const run = "eval-diamond"
	scope := map[string]bool{"list_workflows": true, "describe_workflow": true, "validate_graph": true, "create_graph": true, "append_nodes": true, "seal_graph": true, "get_status": true, "get_result": true}
	list, err := session.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	var tools []any
	for _, tool := range list.Tools {
		if scope[tool.Name] {
			tools = append(tools, map[string]any{"type": "function", "function": map[string]any{"name": tool.Name, "description": tool.Description, "parameters": tool.InputSchema}})
		}
	}
	if len(tools) != len(scope) {
		t.Fatal("missing scoped evaluation tools")
	}
	skill, err := os.ReadFile("../../skills/stepharbor/SKILL.md")
	if err != nil {
		t.Fatal(err)
	}
	reference, err := os.ReadFile("../../skills/stepharbor/references/operator.md")
	if err != nil {
		t.Fatal(err)
	}
	messages := []any{
		map[string]any{"role": "system", "content": string(skill) + "\n" + string(reference)},
		map[string]any{"role": "user", "content": "Use the registered sum capability and run_id eval-diamond. Discover and describe the capability, validate the initial graph, create an OPEN graph with only node a (input 1), then append b (input 2, depends on a), c (input 3, depends on a), and d (input 4, depends on b and c). Seal it. Use status and retrieve its persisted result, then respond with only a JSON object containing integer answer, the value of d. This is a disposable evaluation fixture; do not use other capabilities or run IDs."},
	}
	httpClient := &http.Client{
		Transport: &http.Transport{Proxy: nil},
		Timeout:   90 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	defer httpClient.CloseIdleConnections()
	accepted := make(map[string]wire.Node)
	seen := make(map[string]bool)
	calls := 0
	var durable json.RawMessage
	start := time.Now()
	for round := 1; round <= 20; round++ {
		message, err := ollamaMessage(ctx, httpClient, model, messages, tools)
		if err != nil {
			t.Fatal(err)
		}
		messages = append(messages, message)
		var reply struct {
			Content   string `json:"content"`
			ToolCalls []struct {
				Function struct {
					Name      string                     `json:"name"`
					Arguments map[string]json.RawMessage `json:"arguments"`
				} `json:"function"`
			} `json:"tool_calls"`
		}
		if err := json.Unmarshal(message, &reply); err != nil {
			t.Fatal(err)
		}
		if len(reply.ToolCalls) == 0 {
			if err := judgeAgent(reply.Content, durable, accepted, seen); err != nil {
				t.Fatalf("model=%s rounds=%d calls=%d: %v", model, round, calls, err)
			}
			t.Logf("PASS model=%s rounds=%d calls=%d elapsed=%s", model, round, calls, time.Since(start))
			return
		}
		for _, toolCall := range reply.ToolCalls {
			calls++
			if calls > 32 {
				t.Fatal("model exceeded tool call budget")
			}
			name, args := toolCall.Function.Name, toolCall.Function.Arguments
			req, err := scopedEvalRequest(name, args, scope, run)
			if err != nil {
				t.Fatal(err)
			}
			result, err := session.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
			if err != nil {
				t.Fatal(err)
			}
			if len(result.Content) != 1 {
				t.Fatal("unexpected tool response")
			}
			content, ok := result.Content[0].(*mcp.TextContent)
			if !ok || len(content.Text) > 64<<10 {
				t.Fatal("invalid or oversized fixture response")
			}
			t.Logf("round=%d tool=%s error=%t", round, name, result.IsError)
			if !result.IsError {
				seen[name] = true
				if name == "create_graph" || name == "append_nodes" {
					for _, node := range req.Nodes {
						accepted[node.ID] = node
					}
				}
				if name == "get_result" {
					durable = json.RawMessage(content.Text)
				}
			}
			messages = append(messages, map[string]any{"role": "tool", "tool_name": name, "content": content.Text})
		}
	}
	t.Fatal("model exceeded round budget")
}

func ollamaMessage(ctx context.Context, client *http.Client, model string, messages, tools []any) (json.RawMessage, error) {
	raw, err := json.Marshal(map[string]any{"model": model, "messages": messages, "tools": tools, "stream": false, "options": map[string]any{"temperature": 0, "num_predict": 2048}})
	if err != nil || len(raw) > 1<<20 {
		return nil, errors.New("evaluation: invalid or oversized model request")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://127.0.0.1:11434/api/chat", bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	body, err := io.ReadAll(io.LimitReader(res.Body, (1<<20)+1))
	if err != nil || len(body) > 1<<20 || res.StatusCode != 200 {
		return nil, fmt.Errorf("evaluation: invalid Ollama response (HTTP %d)", res.StatusCode)
	}
	var out struct {
		Message json.RawMessage `json:"message"`
	}
	if err := json.Unmarshal(body, &out); err != nil || len(out.Message) == 0 {
		return nil, errors.New("evaluation: missing model message")
	}
	return out.Message, nil
}

// The model can exercise only the disposable fixture. No arbitrary code,
// destructive operation, network destination or other run is exposed.
func scopedEvalRequest(name string, args map[string]json.RawMessage, scope map[string]bool, run string) (wire.Request, error) {
	var req wire.Request
	if !scope[name] {
		return req, errors.New("evaluation: tool outside allowlist")
	}
	raw, err := json.Marshal(args)
	if err != nil || len(raw) > 16384 || wire.Decode(bytes.NewReader(raw), &req) != nil || req.Operation != "" {
		return req, errors.New("evaluation: invalid tool arguments")
	}
	if name == "list_workflows" {
		if len(args) != 0 {
			return req, errors.New("evaluation: unexpected discovery arguments")
		}
		return req, nil
	}
	if req.Capability != "sum" || (req.RunID != "" && req.RunID != run) {
		return req, errors.New("evaluation: capability or run outside fixture")
	}
	if name != "describe_workflow" && name != "validate_graph" && req.RunID != run {
		return req, errors.New("evaluation: missing fixture run ID")
	}
	if name == "create_graph" && (len(req.Nodes) != 1 || req.Nodes[0].ID != "a") {
		return req, errors.New("evaluation: initial graph must contain only node a")
	}
	if len(req.Nodes) > 4 {
		return req, errors.New("evaluation: node budget exceeded")
	}
	for _, node := range req.Nodes {
		var input int
		if !slices.Contains([]string{"a", "b", "c", "d"}, node.ID) || json.Unmarshal(node.Input, &input) != nil || input < 1 || input > 4 {
			return req, errors.New("evaluation: input outside fixture")
		}
	}
	return req, nil
}

func judgeAgent(final string, durable json.RawMessage, accepted map[string]wire.Node, seen map[string]bool) error {
	for _, name := range []string{"list_workflows", "describe_workflow", "validate_graph", "create_graph", "append_nodes", "seal_graph", "get_status", "get_result"} {
		if !seen[name] {
			return fmt.Errorf("missing successful tool call: %s", name)
		}
	}
	expected := map[string][]string{"a": nil, "b": {"a"}, "c": {"a"}, "d": {"b", "c"}}
	if len(accepted) != len(expected) {
		return errors.New("incorrect admitted topology")
	}
	for id, parents := range expected {
		n, ok := accepted[id]
		got := slices.Clone(n.DependsOn)
		slices.Sort(got)
		var input int
		if !ok || !slices.Equal(got, parents) || json.Unmarshal(n.Input, &input) != nil || input != int(id[0]-'a')+1 {
			return fmt.Errorf("incorrect admitted node %s", id)
		}
	}
	var persisted struct {
		Data struct {
			Sealed   bool
			Terminal int
			Nodes    []struct{ ID, Status string }
			Values   map[string]int
		}
	}
	if err := json.Unmarshal(durable, &persisted); err != nil || !persisted.Data.Sealed || persisted.Data.Terminal != 4 || len(persisted.Data.Nodes) != 4 || !reflect.DeepEqual(persisted.Data.Values, map[string]int{"a": 1, "b": 3, "c": 4, "d": 11}) {
		return errors.New("persisted graph did not match expected values")
	}
	for _, node := range persisted.Data.Nodes {
		if node.Status != "succeeded" {
			return errors.New("persisted node did not succeed")
		}
	}
	var answer struct {
		Answer int `json:"answer"`
	}
	if err := wire.Decode(strings.NewReader(final), &answer); err != nil || answer.Answer != persisted.Data.Values["d"] {
		return errors.New("final answer does not match the persisted result")
	}
	return nil
}

func TestAgentJudgeRejectsUnsupportedAnswer(t *testing.T) {
	if err := judgeAgent(`{"answer":11}`, nil, nil, nil); err == nil {
		t.Fatal("accepted answer without execution")
	}
	if _, err := scopedEvalRequest("cancel_run", nil, map[string]bool{}, "eval-diamond"); err == nil {
		t.Fatal("accepted destructive tool")
	}
	if _, err := scopedEvalRequest("get_result", map[string]json.RawMessage{"capability": json.RawMessage(`"sum"`), "run_id": json.RawMessage(`"other"`)}, map[string]bool{"get_result": true}, "eval-diamond"); err == nil {
		t.Fatal("accepted unrelated run")
	}
}
