package search

import (
	"reflect"
	"testing"

	"github.com/liangyt123/stepharbor/src/dag"
)

func TestRoundNodesPreserveDependencies(t *testing.T) {
	got := RoundNodes(2, [][]string{{"plan"}, {"a", "b"}, {"review"}}, func(round int, role string) string { return role })
	want := []dag.Node[string]{
		{ID: "r01-plan", Input: "plan"},
		{ID: "r01-a", Input: "a", DependsOn: []string{"r01-plan"}},
		{ID: "r01-b", Input: "b", DependsOn: []string{"r01-plan"}},
		{ID: "r01-review", Input: "review", DependsOn: []string{"r01-plan", "r01-a", "r01-b"}},
		{ID: "r02-plan", Input: "plan", DependsOn: []string{"r01-review"}},
		{ID: "r02-a", Input: "a", DependsOn: []string{"r02-plan"}},
		{ID: "r02-b", Input: "b", DependsOn: []string{"r02-plan"}},
		{ID: "r02-review", Input: "review", DependsOn: []string{"r02-plan", "r02-a", "r02-b"}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("nodes=%+v", got)
	}
	got[1].DependsOn[0] = "changed"
	if got[2].DependsOn[0] != "r01-plan" {
		t.Fatal("shared mutable dependencies")
	}
}

func TestRoundNodesRejectInvalidTemplates(t *testing.T) {
	for _, phases := range [][][]string{nil, {{}}, {{"a"}, {"a"}}, {{"A"}}, {{""}}} {
		if got := RoundNodes(1, phases, func(int, string) int { return 0 }); got != nil {
			t.Fatalf("invalid template accepted: %v", phases)
		}
	}
	if got := RoundNodes(501, [][]string{{"a", "b"}}, func(int, string) int { return 0 }); got != nil {
		t.Fatal("oversized graph accepted")
	}
}
