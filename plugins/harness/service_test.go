package harness

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/liangyt123/stepharbor/src/dag"
	"github.com/liangyt123/stepharbor/src/service"
	"github.com/liangyt123/stepharbor/src/service/wire"
)

func TestServiceEvidence(t *testing.T) {
	runID := fmt.Sprintf("agent-%x", sha256.Sum256([]byte("my-agent:tool:1")))
	graph := dag.Result[json.RawMessage]{GraphSnapshot: dag.GraphSnapshot{GraphSpec: dag.GraphSpec{ID: "fixture", Sealed: true}, Terminal: 1, Nodes: []dag.GraphNode{{ID: "node", Status: dag.Succeeded}}}, Values: map[string]json.RawMessage{"node": json.RawMessage(`"` + strings.Repeat("数学", 2000) + `"`)}}
	raw, err := json.Marshal(graph)
	if err != nil {
		t.Fatal(err)
	}
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		var req service.Request
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
		}
		if req.Operation != "result" || req.BindingID != "binding" || req.Capability != "research" {
			t.Errorf("unexpected request %+v", req)
		}
		if req.RunID != runID {
			_ = json.NewEncoder(w).Encode(wire.Failure("not_found", "missing"))
			return
		}
		_ = json.NewEncoder(w).Encode(service.Response{Data: graph})
	}))
	defer server.Close()
	client, err := wire.NewClient(server.URL, strings.Repeat("x", 32))
	if err != nil {
		t.Fatal(err)
	}
	tool := serviceTool{client: client, descriptor: service.Descriptor{Name: "research", Kind: "dag", BindingID: "binding"}}
	var assembled strings.Builder
	for offset := 0; ; {
		output, err := tool.Execute(context.Background(), "my-agent:tool:2", Action{Kind: evidenceTool, Input: fmt.Sprintf(`{"Turn":1,"Offset":%d}`, offset)})
		if err != nil || len(output) > 8192 {
			t.Fatalf("page: %v %d", err, len(output))
		}
		var page struct {
			NextOffset   int
			Done         bool
			JSONFragment string
		}
		if err := json.Unmarshal([]byte(output), &page); err != nil {
			t.Fatal(err)
		}
		assembled.WriteString(page.JSONFragment)
		if page.Done {
			break
		}
		if page.NextOffset <= offset {
			t.Fatal("page made no progress")
		}
		offset = page.NextOffset
	}
	if assembled.String() != string(raw) {
		t.Fatal("evidence altered")
	}
	before := requests.Load()
	for _, bad := range []string{`{"Turn":2}`, `{"Turn":1,"RunID":"other"}`, `{"Turn":1,"Offset":-1}`} {
		if _, err := tool.Execute(context.Background(), "my-agent:tool:2", Action{Kind: evidenceTool, Input: bad}); err == nil {
			t.Fatal("accepted " + bad)
		}
	}
	if requests.Load() != before {
		t.Fatal("invalid action reached service")
	}
	output, err := tool.Execute(context.Background(), "other-agent:tool:2", Action{Kind: evidenceTool, Input: `{"Turn":1}`})
	if err != nil || !strings.Contains(output, `"code":"not_found"`) || strings.Contains(output, "数学") {
		t.Fatalf("cross-agent evidence: %s %v", output, err)
	}
}
