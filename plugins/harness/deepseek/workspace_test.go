package deepseek_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"stepharbor"
	"stepharbor/plugins/harness"
	"stepharbor/plugins/harness/deepseek"
)

type model struct{}

func (model) Next(_ context.Context, s harness.AgentState) (harness.Action, error) {
	if len(s.History) == 0 {
		return harness.Action{Kind: deepseek.WorkspaceTool, Input: "{}"}, nil
	}
	return harness.Action{Kind: "answer", Input: s.History[0]}, nil
}

func TestWorkspaceRejectsInvalidCalls(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	w, err := deepseek.NewWorkspace(exe, exe, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range []harness.Action{{Kind: "bash", Input: "{}"}, {Kind: deepseek.WorkspaceTool, Input: "null"}, {Kind: deepseek.WorkspaceTool, Input: `{"source":"other"}`}, {Kind: deepseek.WorkspaceTool, Input: "[]"}} {
		if _, err := w.Execute(context.Background(), "job:tool:1", a); err == nil {
			t.Fatalf("invalid action accepted: %+v", a)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := w.Execute(ctx, "job:tool:1", harness.Action{Kind: deepseek.WorkspaceTool, Input: "{}"}); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected cancellation, got %v", err)
	}
}

func TestNativeWorkspaceTool(t *testing.T) {
	host := os.Getenv("STEPHARBOR_DEEPSEEK_HOST")
	if host == "" {
		t.Skip("requires optional upstream Node installation")
	}
	payload := os.Getenv("STEPHARBOR_DEEPSEEK_PAYLOAD")
	w, err := deepseek.NewWorkspace(os.Getenv("STEPHARBOR_DEEPSEEK_NODE"), host, payload)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	if _, err := w.Describe(ctx); err != nil {
		t.Fatal(err)
	}
	plan, err := harness.Build(harness.Config{Name: "deepseek-workspace", Version: "1", Model: model{}, Tool: w, Tools: map[string]bool{deepseek.WorkspaceTool: false}, Ask: func(context.Context, string, string, harness.Action) error { return errors.New("unexpected approval") }, ApprovalTimeout: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	result, err := stepharbor.RunFlow(ctx, stepharbor.Config{Storage: stepharbor.SQLite(filepath.Join(t.TempDir(), "agent.db"))}, plan, "workspace-test", harness.AgentState{Task: "Discover prepared workspace dependencies", MaxTurns: 2})
	if err != nil {
		t.Fatal(err)
	}
	if result.Status != "completed" || result.Turns != 2 || len(result.History) != 1 {
		t.Fatalf("unexpected result: %+v", result)
	}
	var deps struct {
		Python              string            `json:"python"`
		PythonDistributions map[string]string `json:"pythonDistributions"`
	}
	if err := json.Unmarshal([]byte(result.Answer), &deps); err != nil {
		t.Fatal(err)
	}
	if deps.Python != filepath.Join(payload, "dependencies", "python", "bin", "python3") || deps.PythonDistributions["numpy"] != "2.2.0" {
		t.Fatalf("unexpected upstream metadata: %+v", deps)
	}
	t.Log("DEEPSEEK_NATIVE_WORKSPACE passed: persisted harness invokes actual upstream plugin")
}
