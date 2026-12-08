package search

import (
	"context"
	"errors"
	"testing"

	"github.com/liangyt123/stepharbor/src/dag"
)

type graphFixture struct {
	snapshot dag.GraphSnapshot
	appends  int
	seals    int
	lostAck  bool
}

func (g *graphFixture) Snapshot(context.Context, string) (dag.GraphSnapshot, error) {
	return g.snapshot, nil
}

func (g *graphFixture) Append(_ context.Context, _ string, nodes []dag.Node[int]) error {
	g.appends++
	for _, node := range nodes {
		g.snapshot.Nodes = append(g.snapshot.Nodes, dag.GraphNode{ID: node.ID})
	}
	if g.lostAck {
		return errors.New("ambiguous response")
	}
	return nil
}

func (g *graphFixture) Seal(context.Context, string) error {
	g.seals++
	g.snapshot.Sealed = true
	return nil
}

func (g *graphFixture) Await(context.Context, string) (dag.Result[int], error) {
	return dag.Result[int]{GraphSnapshot: g.snapshot}, nil
}

func TestAppendOnceReconcilesCheckpointedIDs(t *testing.T) {
	ctx := context.Background()
	g := &graphFixture{lostAck: true}
	nodes := []dag.Node[int]{{ID: "a"}, {ID: "b"}}
	for i := 0; i < 2; i++ {
		if err := AppendOnce(ctx, g, "run", nodes); err != nil {
			t.Fatal(err)
		}
	}
	if g.appends != 1 {
		t.Fatalf("appends=%d", g.appends)
	}
	if err := AppendOnce(ctx, g, "run", []dag.Node[int]{{ID: "a"}, {ID: "c"}}); err == nil || g.appends != 1 {
		t.Fatal("partial expansion accepted")
	}
	if err := AppendOnce(ctx, g, "run", []dag.Node[int]{{ID: "a"}, {ID: "a"}}); err == nil {
		t.Fatal("duplicate IDs accepted")
	}
}

func TestAwaitTerminalSealsFailedNodeOwnedGraph(t *testing.T) {
	g := &graphFixture{snapshot: dag.GraphSnapshot{Terminal: 1, Nodes: []dag.GraphNode{{ID: "failed", Status: dag.Failed}}}}
	result, err := AwaitTerminal[int](context.Background(), g, "run")
	if err != nil || !result.Done() || g.seals != 1 || result.Nodes[0].Status != dag.Failed {
		t.Fatalf("result=%+v err=%v", result, err)
	}
}
