package workflow

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/liangyt123/stepharbor/src/dag"
)

func fixtureDefinition() Definition {
	return Definition{
		ID: "game-build", Version: "v1",
		Nodes: []Node{
			{ID: "design", Capability: "game.design", CapabilityVersion: "1", Input: json.RawMessage(`{"theme":"space"}`)},
			{ID: "build", Capability: "game.build", CapabilityVersion: "2", Input: json.RawMessage(`{"target":"pc"}`), DependsOn: []string{"design"}},
		},
	}
}

func TestCompileProducesPinnedTopologicalNodes(t *testing.T) {
	definition := fixtureDefinition()
	compiled, err := Compile(definition, dag.Limits{MaxNodes: 10, MaxParallel: 4})
	if err != nil {
		t.Fatal(err)
	}
	if compiled.DefinitionID != definition.ID || compiled.DefinitionVersion != definition.Version ||
		len(compiled.Digest) != 64 || len(compiled.Nodes) != 2 {
		t.Fatalf("compiled=%+v", compiled)
	}
	if compiled.Nodes[1].DependsOn[0] != "design" ||
		compiled.Nodes[1].Input.WorkflowDigest != compiled.Digest ||
		compiled.Nodes[1].Input.CapabilityVersion != "2" {
		t.Fatalf("compiled node lost provenance: %+v", compiled.Nodes[1])
	}
}

func TestCompileRejectsInvalidTopologyAndInputs(t *testing.T) {
	tests := []struct {
		name   string
		edit   func(*Definition)
		limits dag.Limits
	}{
		{name: "forward dependency", edit: func(d *Definition) { d.Nodes[0].DependsOn = []string{"build"} }, limits: dag.Limits{MaxNodes: 10, MaxParallel: 2}},
		{name: "duplicate dependency", edit: func(d *Definition) { d.Nodes[1].DependsOn = []string{"design", "design"} }, limits: dag.Limits{MaxNodes: 10, MaxParallel: 2}},
		{name: "invalid input", edit: func(d *Definition) { d.Nodes[0].Input = json.RawMessage(`[]`) }, limits: dag.Limits{MaxNodes: 10, MaxParallel: 2}},
		{name: "unknown capability name", edit: func(d *Definition) { d.Nodes[0].Capability = "Game.Design" }, limits: dag.Limits{MaxNodes: 10, MaxParallel: 2}},
		{name: "duplicate node", edit: func(d *Definition) { d.Nodes[1].ID = d.Nodes[0].ID }, limits: dag.Limits{MaxNodes: 10, MaxParallel: 2}},
		{name: "node budget", edit: func(d *Definition) {}, limits: dag.Limits{MaxNodes: 1, MaxParallel: 1}},
		{name: "invalid limits", edit: func(d *Definition) {}, limits: dag.Limits{}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			definition := fixtureDefinition()
			test.edit(&definition)
			if _, err := Compile(definition, test.limits); err == nil {
				t.Fatal("expected validation error")
			}
		})
	}
}

func TestDecodeDefinitionRejectsUnknownFieldsAndTrailingJSON(t *testing.T) {
	valid := `{"id":"x","version":"1","nodes":[{"id":"a","capability":"demo.run","capability_version":"1","input":{"x":1}}]}`
	if _, err := DecodeDefinition([]byte(valid)); err != nil {
		t.Fatal(err)
	}
	if _, err := DecodeDefinition([]byte(`{"id":"x","version":"1","nodes":[{"id":"a","capability":"demo.run","capability_version":"1","input":{"x":1},"unexpected":true}]}`)); err == nil {
		t.Fatal("expected unknown node field rejection")
	}
	if _, err := DecodeDefinition([]byte(valid + " {}")); err == nil {
		t.Fatal("expected trailing JSON rejection")
	}
	if _, err := DecodeDefinition(make([]byte, MaxDefinitionBytes+1)); err == nil {
		t.Fatal("expected oversized definition rejection")
	}
}

func TestRegistryRegistrationAndSnapshotAreImmutable(t *testing.T) {
	registry := NewRegistry()
	capability := Capability{
		Name: "demo.run", Version: "1", Description: "Run a demo operation.",
		InputSchema: json.RawMessage(`{"type":"object"}`),
		Validate:    func(json.RawMessage) error { return nil },
		Execute: func(_ context.Context, input json.RawMessage, _ []dag.Parent[Result]) (json.RawMessage, error) {
			return input, nil
		},
	}
	if err := registry.Register(capability); err != nil {
		t.Fatal(err)
	}
	if err := registry.Register(capability); err == nil {
		t.Fatal("expected duplicate capability rejection")
	}
	snapshot, err := registry.snapshot()
	if err != nil {
		t.Fatal(err)
	}
	if err := snapshot.Register(capability); err == nil {
		t.Fatal("expected sealed registry rejection")
	}
	if len(snapshot.Descriptors()) != 1 {
		t.Fatal("snapshot lost registered capability")
	}
}
