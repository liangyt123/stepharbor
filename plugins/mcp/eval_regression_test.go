package main

import (
	"encoding/json"
	"testing"

	"github.com/liangyt123/stepharbor/src/service/wire"
)

// Independent fixture: the final answer matches the values. A forged or
// incomplete state list must still fail; the answer is not its own oracle.
func TestEvalBindsEveryPersistedNode(t *testing.T) {
	admitted := map[string]wire.Node{
		"a": {ID: "a", Input: json.RawMessage("1")},
		"b": {ID: "b", Input: json.RawMessage("2"), DependsOn: []string{"a"}},
		"c": {ID: "c", Input: json.RawMessage("3"), DependsOn: []string{"a"}},
		"d": {ID: "d", Input: json.RawMessage("4"), DependsOn: []string{"b", "c"}},
	}
	seen := map[string]bool{"list_workflows": true, "describe_workflow": true, "validate_graph": true, "create_graph": true, "append_nodes": true, "seal_graph": true, "get_status": true, "get_result": true}
	for _, tc := range []struct {
		name string
		ids  []string
		ok   bool
	}{
		{"valid-unordered", []string{"d", "b", "a", "c"}, true},
		{"four-copies-of-a", []string{"a", "a", "a", "a"}, false},
		{"unrelated-node", []string{"a", "b", "c", "else"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var nodes []map[string]string
			for _, id := range tc.ids {
				nodes = append(nodes, map[string]string{"ID": id, "Status": "succeeded"})
			}
			raw, err := json.Marshal(map[string]any{"data": map[string]any{"Sealed": true, "Terminal": 4, "Nodes": nodes, "Values": map[string]int{"a": 1, "b": 3, "c": 4, "d": 11}}})
			if err != nil {
				t.Fatal(err)
			}
			err = judgeAgent(`{"answer":11}`, raw, admitted, seen)
			if (err == nil) != tc.ok {
				t.Fatalf("correct answer with node IDs %v: got err=%v, want accepted=%t", tc.ids, err, tc.ok)
			}
		})
	}
}

func TestEvalSeparatesCleanRecoveredAndUnscored(t *testing.T) {
	for _, tc := range []struct {
		name, code, tool, want string
		sealed                 bool
		rejected, polls        int
	}{
		{"ordinary-result-poll", "not_ready", "get_result", "pass_clean", true, 0, 1},
		{"premature-result", "not_ready", "get_result", "pass_after_rejection", false, 1, 0},
		{"recovered-input", "invalid_input", "append_nodes", "pass_after_rejection", true, 1, 0},
		{"interrupted-service", "transport_failed", "append_nodes", "unscored", true, 0, 0},
		{"unknown-error", "not_a_known_fault", "get_result", "unscored", false, 0, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := evalScore{Outcome: "unscored"}
			if err := s.observeFault(tc.tool, `{"error":{"code":"`+tc.code+`"}}`, tc.sealed); err == nil {
				s.finish()
			}
			if s.Outcome != tc.want || s.Rejections != tc.rejected || s.NotReady != tc.polls {
				t.Fatalf("score=%+v", s)
			}
			t.Logf("outcome=%s rejected=%d polls=%d", s.Outcome, s.Rejections, s.NotReady)
		})
	}
}

func TestEvalUsesDistributedSkill(t *testing.T) {
	p, err := evalPrompt("../../.agents/skills/stepharbor")
	if err != nil || p == "" {
		t.Fatalf("canonical sources unavailable: %v", err)
	}
	if _, err = evalPrompt(t.TempDir()); err == nil {
		t.Fatal("missing installed skill was accepted")
	}
}
