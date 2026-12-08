package main

import (
	"context"
	"errors"
	"strings"

	recordcodec "github.com/liangyt123/stepharbor/plugins/codec/record"
	"github.com/liangyt123/stepharbor/src/dag"
	"github.com/liangyt123/stepharbor/src/workflow"
)

type researchNode struct {
	Path  string
	Depth int
}

// researchGraph declares a shared context and the bounded evidence graph.
// The original recursive tree remains a separate orchestration example.
func researchGraph(depth int) []dag.Node[researchNode] {
	nodes := []dag.Node[researchNode]{{ID: "context"}}
	var add func(string, int)
	add = func(path string, remaining int) {
		deps := []string{"context"}
		if remaining > 0 {
			add(path+"a", remaining-1)
			add(path+"b", remaining-1)
			deps = []string{path + "a", path + "b"}
		}
		nodes = append(nodes, dag.Node[researchNode]{ID: path, Input: researchNode{Path: path, Depth: remaining}, DependsOn: deps})
	}
	add("q", depth)
	return nodes
}

func researchGraphPlan() (*workflow.Plan[dag.Task[researchNode, answer], answer], error) {
	type task = dag.Task[researchNode, answer]
	return workflow.Flow(recordcodec.RecordOptions{}, "research-graph-node", "1", func(t task) answer {
		if t.ID == "context" {
			return answer{}
		}
		if t.Input.Depth == 0 {
			return answer{Leaves: []string{t.Input.Path}}
		}
		var result answer
		for _, p := range t.Parents {
			result.Leaves = append(result.Leaves, p.Value.Leaves...)
		}
		return result
	}, workflow.Transform("validate", func(_ context.Context, t task) (task, error) {
		if t.ID == "context" {
			return t, nil
		}
		q := t.Input
		if q.Depth < 0 || q.Depth > 2 || q.Path != t.ID {
			return t, errors.New("research: invalid graph question")
		}
		if q.Depth == 0 {
			if len(t.Parents) != 1 || t.Parents[0].ID != "context" {
				return t, errors.New("research: missing shared context")
			}
			return t, nil
		}
		if len(t.Parents) != 2 {
			return t, errors.New("research: missing subquestion")
		}
		for i, p := range t.Parents {
			prefix := q.Path + string(rune('a'+i))
			if p.ID != prefix || len(p.Value.Leaves) != 1<<(q.Depth-1) {
				return t, errors.New("research: invalid subtree")
			}
			for _, leaf := range p.Value.Leaves {
				if !strings.HasPrefix(leaf, prefix) {
					return t, errors.New("research: invalid lineage")
				}
			}
		}
		return t, nil
	}))
}
