package main

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestInstalledMCP(t *testing.T) {
	binary := os.Getenv("STEPHARBOR_E2E_MCP")
	if binary == "" {
		t.Skip("requires installed local service and MCP binary")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	open := func() *mcp.ClientSession {
		t.Helper()
		cmd := exec.CommandContext(ctx, binary)
		cmd.Stderr = os.Stderr
		session, err := mcp.NewClient(&mcp.Implementation{Name: "installed-test", Version: "1"}, nil).Connect(ctx, &mcp.CommandTransport{Command: cmd}, nil)
		if err != nil {
			t.Fatal(err)
		}
		return session
	}
	call := func(s *mcp.ClientSession, name string, args map[string]any) *mcp.CallToolResult {
		t.Helper()
		res, err := s.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	text := func(res *mcp.CallToolResult) string {
		t.Helper()
		return res.Content[0].(*mcp.TextContent).Text
	}
	ok := func(res *mcp.CallToolResult) {
		t.Helper()
		if res.IsError {
			t.Fatal(text(res))
		}
	}
	s := open()
	defer s.Close()
	ok(call(s, "list_workflows", map[string]any{}))
	ok(call(s, "create_graph", map[string]any{"capability": "sum", "run_id": "e2e-graph", "nodes": []any{map[string]any{"id": "a", "input": 1}}}))
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	// Restart the MCP process; the service retains the open graph.
	s = open()
	defer s.Close()
	ok(call(s, "append_nodes", map[string]any{"capability": "sum", "run_id": "e2e-graph", "nodes": []any{map[string]any{"id": "b", "input": 2, "depends_on": []string{"a"}}}}))
	ok(call(s, "seal_graph", map[string]any{"capability": "sum", "run_id": "e2e-graph"}))
	ok(call(s, "submit_run", map[string]any{"capability": "double", "run_id": "e2e-task", "input": 21}))
	duplicate := call(s, "submit_run", map[string]any{"capability": "double", "run_id": "e2e-task", "input": 100})
	if !duplicate.IsError || !strings.Contains(text(duplicate), "already_exists") {
		t.Fatal(text(duplicate))
	}
	await := func(capability, run string) map[string]any {
		t.Helper()
		for {
			result := call(s, "get_result", map[string]any{"capability": capability, "run_id": run})
			if !result.IsError {
				var response struct {
					Data map[string]any
				}
				if err := json.Unmarshal([]byte(text(result)), &response); err != nil {
					t.Fatal(err)
				}
				return response.Data
			}
			if !strings.Contains(text(result), "not_ready") {
				t.Fatal(text(result))
			}
			select {
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			case <-time.After(20 * time.Millisecond):
			}
		}
	}
	if got := await("sum", "e2e-graph")["Values"].(map[string]any)["b"]; got != float64(3) {
		t.Fatal(got)
	}
	if got := await("double", "e2e-task")["value"]; got != float64(42) {
		t.Fatal(got)
	}
}
