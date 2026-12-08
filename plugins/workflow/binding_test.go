package workflow

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/liangyt123/stepharbor"
	"github.com/liangyt123/stepharbor/plugins/codec/record"
	"github.com/liangyt123/stepharbor/plugins/storage/preset"
	"github.com/liangyt123/stepharbor/src/dag"
)

func TestBindDAGRunsRegisteredCapabilities(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	registry := NewRegistry()
	capability := Capability{
		Name: "math.add", Version: "1", Description: "Add a value to parent outputs.",
		InputSchema: json.RawMessage(`{"type":"object","properties":{"value":{"type":"integer"}},"required":["value"],"additionalProperties":false}`),
		Validate: func(raw json.RawMessage) error {
			var input struct {
				Value int `json:"value"`
			}
			if err := json.Unmarshal(raw, &input); err != nil {
				return err
			}
			if input.Value < 0 {
				return errors.New("value must be non-negative")
			}
			return nil
		},
		Execute: func(_ context.Context, raw json.RawMessage, parents []dag.Parent[Result]) (json.RawMessage, error) {
			var input struct {
				Value int `json:"value"`
			}
			if err := json.Unmarshal(raw, &input); err != nil {
				return nil, err
			}
			total := input.Value
			for _, parent := range parents {
				var value struct {
					Value int `json:"value"`
				}
				if err := json.Unmarshal(parent.Value.Output, &value); err != nil {
					return nil, err
				}
				total += value.Value
			}
			return json.Marshal(map[string]int{"value": total})
		},
	}
	if err := registry.Register(capability); err != nil {
		t.Fatal(err)
	}

	app, err := stepharbor.Open(ctx, preset.SQLite(filepath.Join(t.TempDir(), "workflow.db"), preset.WithWorkers(2)))
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	binding, err := BindDAG(app, record.RecordOptions{}, "dynamic-workflow", "1", dag.Limits{MaxNodes: 10, MaxParallel: 2}, registry)
	if err != nil {
		t.Fatal(err)
	}
	lateCapability := capability
	lateCapability.Name = "math.subtract"
	if err := registry.Register(lateCapability); err != nil {
		t.Fatalf("registering a later capability should not mutate the existing binding: %v", err)
	}
	if err := app.Start(ctx); err != nil {
		t.Fatal(err)
	}

	definition := Definition{ID: "addition", Version: "1", Nodes: []Node{
		{ID: "first", Capability: "math.add", CapabilityVersion: "1", Input: json.RawMessage(`{"value":1}`)},
		{ID: "second", Capability: "math.add", CapabilityVersion: "1", Input: json.RawMessage(`{"value":2}`), DependsOn: []string{"first"}},
	}}
	compiled, err := binding.Compile(definition)
	if err != nil {
		t.Fatal(err)
	}
	result, err := binding.Handle.Run(ctx, "addition-run", compiled.Nodes)
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Value int `json:"value"`
	}
	if err := json.Unmarshal(result.Values["second"].Output, &got); err != nil || got.Value != 3 {
		t.Fatalf("result=%s err=%v", result.Values["second"].Output, err)
	}

	definition.Nodes[1].Capability = "math.subtract"
	if _, err := binding.Compile(definition); err == nil {
		t.Fatal("capability registered after binding was accepted")
	}
	definition.Nodes[1].Capability = "math.add"
	definition.Nodes[1].CapabilityVersion = "missing"
	if _, err := binding.Compile(definition); err == nil {
		t.Fatal("unknown capability version accepted")
	}
}
