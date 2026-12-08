package search

import appstorage "github.com/liangyt123/stepharbor/plugins/storage/application"

import (
	"context"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/liangyt123/stepharbor"
	recordcodec "github.com/liangyt123/stepharbor/plugins/codec/record"
	"github.com/liangyt123/stepharbor/src/dag"
	"github.com/liangyt123/stepharbor/src/workflow"
)

func TestRunGraphResume(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cfg := stepharbor.Config{Storage: appstorage.SQLite(filepath.Join(t.TempDir(), "sealed.db")), Workers: 1, RecordCodec: recordcodec.RecordOptions{}}
	type task = dag.Task[int, int]
	plan, err := workflow.Flow(recordcodec.RecordOptions{}, "sum-node", "1", func(t task) int { return t.Input },
		workflow.Transform("sum", func(_ context.Context, t task) (task, error) {
			for _, parent := range t.Parents {
				t.Input += parent.Value
			}
			return t, nil
		}))
	if err != nil {
		t.Fatal(err)
	}
	run := GraphRun[int]{Name: "sum", Version: "1", ID: "run", Limits: dag.Limits{MaxNodes: 2, MaxParallel: 1},
		Nodes: []dag.Node[int]{{ID: "a", Input: 20}, {ID: "b", Input: 22, DependsOn: []string{"a"}}}}
	first, err := RunGraph(ctx, cfg, run, plan)
	if err != nil || !first.Done() || first.Values["b"] != 42 {
		t.Fatalf("result=%+v err=%v", first, err)
	}
	run.Resume = true
	run.Nodes = nil
	restored, err := RunGraph(ctx, cfg, run, plan)
	if err != nil || !reflect.DeepEqual(first, restored) {
		t.Fatalf("resume=%+v err=%v", restored, err)
	}
}

func TestRunExpandingGraphResume(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cfg := stepharbor.Config{Storage: appstorage.SQLite(filepath.Join(t.TempDir(), "expanding.db")), Workers: 1, RecordCodec: recordcodec.RecordOptions{}}
	type task = dag.Task[int, int]
	build := func(graph **stepharbor.GraphHandle[int, int]) (*workflow.Plan[task, int], error) {
		return workflow.Flow(recordcodec.RecordOptions{}, "expand-node", "1", func(t task) int { return t.Input },
			workflow.Transform("calculate", func(_ context.Context, t task) (task, error) {
				for _, parent := range t.Parents {
					t.Input += parent.Value
				}
				return t, nil
			}),
			ExpansionStage("expand", graph, func(t task) ExpansionDecision[int] {
				if t.ID == "a" {
					return ExpansionDecision[int]{Nodes: []dag.Node[int]{{ID: "b", Input: 22, DependsOn: []string{"a"}}}}
				}
				return ExpansionDecision[int]{Seal: true}
			}))
	}
	run := GraphRun[int]{Name: "expand", Version: "1", ID: "run", Limits: dag.Limits{MaxNodes: 2, MaxParallel: 1},
		Nodes: []dag.Node[int]{{ID: "a", Input: 20}}}
	first, err := RunExpandingGraph(ctx, cfg, run, build)
	if err != nil || !first.Done() || first.Values["b"] != 42 {
		t.Fatalf("result=%+v err=%v", first, err)
	}
	run.Resume = true
	run.Nodes = nil
	restored, err := RunExpandingGraph(ctx, cfg, run, build)
	if err != nil || !reflect.DeepEqual(first, restored) {
		t.Fatalf("resume=%+v err=%v", restored, err)
	}
}
