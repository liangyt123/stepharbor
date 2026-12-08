package deepseek_test

import recordcodec "github.com/liangyt123/stepharbor/plugins/codec/record"
import appstorage "github.com/liangyt123/stepharbor/plugins/storage/application"

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/liangyt123/stepharbor"
	"github.com/liangyt123/stepharbor/plugins/executor"
	"github.com/liangyt123/stepharbor/plugins/harness"
	"github.com/liangyt123/stepharbor/plugins/harness/deepseek"
)

type sandboxModel struct{}

func (sandboxModel) Next(_ context.Context, s harness.AgentState) (harness.Action, error) {
	if len(s.History) == 0 {
		return harness.Action{Kind: workspaceTool, Input: "{}"}, nil
	}
	return harness.Action{Kind: "answer", Input: s.History[0]}, nil
}

func TestSandboxWorkspace(t *testing.T) {
	image := os.Getenv("STEPHARBOR_SANDBOX_IMAGE")
	if image == "" {
		t.Skip("requires prepared Docker test image")
	}
	node, err := exec.LookPath("docker")
	if err != nil {
		t.Fatal(err)
	}
	box, err := executor.NewDocker(node, "/var/run/docker.sock", image, "/usr/local/bin/node", "/app/host.mjs")
	if err != nil {
		t.Fatal(err)
	}
	profile := filepath.Join(t.TempDir(), "profile.json")
	if err := os.WriteFile(profile, []byte(`{"plugins":[{"package":"@deepseek-ai/dsh-tool-workspace-dependencies","config":{"source":"/payload"}}],"tools":["load_workspace_dependencies"]}`), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := deepseek.Open(nil, profile); err == nil {
		t.Fatal("missing sandbox accepted")
	}
	tool, err := deepseek.Open(box, profile)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	if schemas, err := tool.Describe(ctx); err != nil || len(schemas) != 1 {
		t.Fatalf("schema: %v %v", schemas, err)
	}
	plan, err := harness.Build(harness.Config{Name: "sandbox-agent", Version: "1", Model: sandboxModel{}, Tool: tool, Tools: map[string]bool{workspaceTool: false}, Ask: func(context.Context, string, string, harness.Action) error { return errors.New("unexpected approval") }, ApprovalTimeout: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	result, err := stepharbor.RunFlow(ctx, stepharbor.Config{Storage: appstorage.SQLite(filepath.Join(t.TempDir(), "agent.db")), RecordCodec: recordcodec.RecordOptions{}}, plan, "sandbox-test", harness.AgentState{Task: "Inspect immutable runtime", MaxTurns: 2})
	if err != nil {
		t.Fatal(err)
	}
	var deps struct {
		PythonDistributions map[string]string `json:"pythonDistributions"`
	}
	if result.Status != "completed" || json.Unmarshal([]byte(result.Answer), &deps) != nil || deps.PythonDistributions["numpy"] != "2.2.0" {
		t.Fatalf("unexpected result: %+v", result)
	}
	t.Log("DEEPSEEK_SANDBOX passed")
}
