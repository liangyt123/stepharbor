package main

import (
	"testing"

	"stepharbor/src/dag"
)

func TestProjectGraphRejectsInvalidResults(t *testing.T) {
	result := dag.Result[int]{
		GraphSnapshot: dag.GraphSnapshot{Nodes: []dag.GraphNode{{ID: "a", Status: dag.Succeeded}, {ID: "b", Status: dag.Succeeded}}},
		Values:        map[string]int{"a": 1, "b": 2},
	}
	parents := func(int) []string { return nil }
	terminal := func(_ string, v int) bool { return v == 2 }
	if nodes, value, err := projectGraph(result, parents, terminal); err != nil || len(nodes) != 2 || value != 2 {
		t.Fatalf("nodes=%+v value=%d err=%v", nodes, value, err)
	}
	if _, _, err := projectGraph(result, parents, func(string, int) bool { return true }); err == nil {
		t.Fatal("ambiguous terminal accepted")
	}
	if _, _, err := projectGraph(result, parents, func(string, int) bool { return false }); err == nil {
		t.Fatal("missing terminal accepted")
	}
	delete(result.Values, "a")
	if _, _, err := projectGraph(result, parents, terminal); err == nil {
		t.Fatal("missing value accepted")
	}
}
