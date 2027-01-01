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
	"path/filepath"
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
	// A skipped model is not an attempt. Any later setup/provider/transport
	// failure remains unscored instead of distorting the quality denominator.
	score := evalScore{Model: model, Outcome: "unscored"}
	start := time.Now()
	defer func() {
		score.ElapsedMS = time.Since(start).Milliseconds()
		raw, _ := json.Marshal(score)
		t.Logf("EVAL_RESULT %s", raw)
	}()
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
	prompt, err := evalPrompt(filepath.Join(filepath.Dir(binary), "skills", "stepharbor"))
	if err != nil {
		t.Fatal(err)
	}
	messages := []any{
		map[string]any{"role": "system", "content": prompt},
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
	var durable json.RawMessage
	for round := 1; round <= 20; round++ {
		score.Rounds = round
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
				score.Outcome = "mismatch"
				t.Fatal(err)
			}
			score.finish()
			return
		}
		for _, toolCall := range reply.ToolCalls {
			if score.Calls >= 32 {
				score.Outcome = "budget_exhausted"
				t.Fatal("model exceeded tool call budget")
			}
			score.Calls++
			name, args := toolCall.Function.Name, toolCall.Function.Arguments
			req, err := scopedEvalRequest(name, args, scope, run)
			if err != nil {
				score.Outcome = "outside_fixture"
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
			if result.IsError {
				if err := score.observeFault(name, content.Text, seen["seal_graph"]); err != nil {
					t.Fatal(err)
				}
			} else {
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
	score.Outcome = "budget_exhausted"
	t.Fatal("model exceeded round budget")
}

// The report concerns one fixture, not an aggregate or a timing benchmark.
type evalScore struct {
	Model      string `json:"model"`
	Outcome    string `json:"outcome"`
	Rounds     int    `json:"rounds"`
	Calls      int    `json:"tool_requests"`
	Rejections int    `json:"rejected_tool_calls"`
	NotReady   int    `json:"result_polls_not_ready"`
	ElapsedMS  int64  `json:"elapsed_ms"`
}

func (s *evalScore) finish() {
	s.Outcome = "pass_clean"
	if s.Rejections > 0 {
		s.Outcome = "pass_after_rejection"
	}
}

// Only documented input/admission faults can be treated as model feedback.
// A transport or unrecognised failure is not evidence about the model.
func (s *evalScore) observeFault(name, response string, sealed bool) error {
	var out struct {
		Error *wire.Fault `json:"error"`
	}
	if json.Unmarshal([]byte(response), &out) != nil || out.Error == nil {
		return errors.New("evaluation: malformed tool failure")
	}
	switch out.Error.Code {
	case "not_ready":
		if name == "get_result" && sealed {
			s.NotReady++
			return nil
		}
	case "invalid_input", "invalid_graph", "invalid_request", "not_found", "already_exists", "graph_sealed":
	default:
		return fmt.Errorf("evaluation: inconclusive tool failure: %s", out.Error.Code)
	}
	s.Rejections++
	return nil
}

func evalPrompt(dir string) (string, error) {
	skill, err := os.ReadFile(filepath.Join(dir, "SKILL.md"))
	if err != nil {
		return "", err
	}
	ref, err := os.ReadFile(filepath.Join(dir, "references", "operator.md"))
	if err != nil {
		return "", err
	}
	return string(skill) + "\n" + string(ref), nil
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
		Error *wire.Fault
		Data  struct {
			Sealed   bool
			Terminal int
			Nodes    []struct{ ID, Status string }
			Values   map[string]int
		}
	}
	if err := json.Unmarshal(durable, &persisted); err != nil || persisted.Error != nil || !persisted.Data.Sealed || persisted.Data.Terminal != 4 || len(persisted.Data.Nodes) != 4 || !reflect.DeepEqual(persisted.Data.Values, map[string]int{"a": 1, "b": 3, "c": 4, "d": 11}) {
		return errors.New("persisted graph did not match expected values")
	}
	// Verify state for each admitted ID; the values map and row count
	// alone do not establish that every node succeeded.
	unique := make(map[string]bool, len(expected))
	for _, node := range persisted.Data.Nodes {
		if _, ok := expected[node.ID]; !ok || unique[node.ID] {
			return errors.New("incorrect persisted node identity")
		}
		unique[node.ID] = true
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
