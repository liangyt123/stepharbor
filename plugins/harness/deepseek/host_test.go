package deepseek_test

import recordcodec "github.com/liangyt123/stepharbor/plugins/codec/record"
import appstorage "github.com/liangyt123/stepharbor/plugins/storage/application"

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/liangyt123/stepharbor"
	"github.com/liangyt123/stepharbor/plugins/harness"
	"github.com/liangyt123/stepharbor/plugins/harness/deepseek"
)

const workspaceTool = "load_workspace_dependencies"
const listTool = "mcp__stepharbor__list_workflows"

type model struct{}

func (model) Next(_ context.Context, s harness.AgentState) (harness.Action, error) {
	switch len(s.History) {
	case 0:
		return harness.Action{Kind: workspaceTool, Input: "{}"}, nil
	case 1:
		return harness.Action{Kind: listTool, Input: "{}"}, nil
	default:
		return harness.Action{Kind: "answer", Input: s.History[0]}, nil
	}
}

func TestHostRejectsInvalidCalls(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "profile.json")
	write := func(s string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(s), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, bad := range []string{`{"plugins":[],"tools":["x"]}`, `{"plugins":[{"package":"./evil","config":{}}],"tools":["x"]}`, `{"plugins":[{"package":"@deepseek-ai/dsh-tools","config":{}}],"tools":["run_code"]}`} {
		write(bad)
		if _, err := deepseek.OpenTrusted(exe, exe, path); err == nil {
			t.Fatal("invalid profile accepted")
		}
	}
	write(`{"plugins":[{"package":"@deepseek-ai/dsh-tool-workspace-dependencies","config":{}}],"tools":["load_workspace_dependencies"]}`)
	w, err := deepseek.OpenTrusted(exe, exe, path)
	if err != nil {
		t.Fatal(err)
	}
	// Replacing the file after Open must not grant additional tools.
	write(`{"plugins":[{"package":"@deepseek-ai/dsh-tools","config":{}}],"tools":["bash"]}`)
	for _, a := range []harness.Action{{Kind: "bash", Input: "{}"}, {Kind: workspaceTool, Input: "null"}, {Kind: workspaceTool, Input: "[]"}} {
		if _, err := w.Execute(context.Background(), "job:tool:1", a); err == nil {
			t.Fatalf("invalid action accepted: %+v", a)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := w.Execute(ctx, "job:tool:1", harness.Action{Kind: workspaceTool, Input: "{}"}); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected cancellation, got %v", err)
	}
}

func TestNativeWorkspaceTool(t *testing.T) {
	host := os.Getenv("STEPHARBOR_DEEPSEEK_HOST")
	if host == "" {
		t.Skip("requires optional upstream Node installation")
	}
	payload := os.Getenv("STEPHARBOR_DEEPSEEK_PAYLOAD")
	w, err := deepseek.OpenTrusted(os.Getenv("STEPHARBOR_DEEPSEEK_NODE"), host, os.Getenv("STEPHARBOR_DEEPSEEK_PROFILE"))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	schemas, err := w.Describe(ctx)
	if err != nil || len(schemas) != 2 {
		t.Fatalf("schemas=%v err=%v", schemas, err)
	}
	plan, err := harness.Build(harness.Config{Name: "deepseek-profile", Version: "1", Model: model{}, Tool: w, Tools: map[string]bool{workspaceTool: false, listTool: false}, Ask: func(context.Context, string, string, harness.Action) error { return errors.New("unexpected approval") }, ApprovalTimeout: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	result, err := stepharbor.RunFlow(ctx, stepharbor.Config{Storage: appstorage.SQLite(filepath.Join(t.TempDir(), "agent.db")), RecordCodec: recordcodec.RecordOptions{}}, plan, "profile-test", harness.AgentState{Task: "Discover workspace dependencies and workflows", MaxTurns: 3})
	if err != nil {
		t.Fatal(err)
	}
	if result.Status != "completed" || result.Turns != 3 || len(result.History) != 2 {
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
	var workflows struct {
		Data []struct {
			Name string `json:"name"`
		} `json:"data"`
	}
	if err := json.Unmarshal([]byte(result.History[1]), &workflows); err != nil {
		t.Fatal(err)
	}
	names := map[string]bool{}
	for _, v := range workflows.Data {
		names[v.Name] = true
	}
	if len(names) != 2 || !names["double"] || !names["sum"] {
		t.Fatalf("unexpected workflow names: %v", names)
	}
	t.Log("DEEPSEEK_PROFILE passed: persisted harness invokes two upstream plugin references")
}
