package service

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"time"

	"github.com/liangyt123/stepharbor/src/dag"
	"github.com/liangyt123/stepharbor/src/dag/model"
	"github.com/liangyt123/stepharbor/src/service/wire"
)

// SealedResult refers to one durable graph; a validation fault is not a result.
type SealedResult struct {
	RunID string
	Graph *dag.Result[json.RawMessage] `json:",omitempty"`
	Fault *Fault                       `json:",omitempty"`
}

func sealedRunID(key string) string { return fmt.Sprintf("agent-%x", sha256.Sum256([]byte(key))) }

// ReadSealedGraph reads the terminal receipt associated with a stable caller
// key, without submitting or changing work. A fault remains separate from data.
func ReadSealedGraph(ctx context.Context, c *Client, descriptor Descriptor, key string) (SealedResult, error) {
	run := SealedResult{RunID: sealedRunID(key)}
	if ctx == nil || c == nil || key == "" || descriptor.Kind != "dag" || !model.ValidID(descriptor.Name) || descriptor.BindingID == "" {
		return run, fmt.Errorf("invalid sealed graph request")
	}
	graph, fault, err := wire.Call[dag.Result[json.RawMessage]](ctx, c, Request{Capability: descriptor.Name, BindingID: descriptor.BindingID, RunID: run.RunID, Operation: "result"})
	if err != nil {
		return run, err
	}
	if fault != nil {
		run.Fault = fault
		return run, nil
	}
	if !graph.Done() {
		return run, fmt.Errorf("invalid sealed graph receipt")
	}
	run.Graph = &graph
	return run, nil
}

// RunSealedGraph submits independent jobs using a caller-owned stable key.
// The discovered binding must match on every request, including retries.
// Node IDs commit to the input batch. A retry reconciles the same graph,
// rejecting conflicts. Context cancellation only stops waiting, not the graph.
func RunSealedGraph(ctx context.Context, c *Client, descriptor Descriptor, key string, inputs []json.RawMessage) (SealedResult, error) {
	if ctx == nil || c == nil || key == "" || descriptor.Kind != "dag" || !model.ValidID(descriptor.Name) || descriptor.BindingID == "" || len(inputs) == 0 || len(inputs) > 1000 {
		return SealedResult{}, fmt.Errorf("invalid sealed graph request")
	}
	if _, ok := ctx.Deadline(); !ok {
		return SealedResult{}, fmt.Errorf("sealed graph wait requires a deadline")
	}
	raw, err := json.Marshal(inputs)
	if err != nil || len(raw) > MaxRequest {
		return SealedResult{}, fmt.Errorf("invalid sealed graph input")
	}
	run := SealedResult{RunID: sealedRunID(key)}
	req := Request{Capability: descriptor.Name, BindingID: descriptor.BindingID, RunID: run.RunID, Operation: "status"}
	nodes := make([]Node, len(inputs))
	expected := make(map[string]bool, len(inputs))
	batch := sha256.Sum256(raw)
	for i, input := range inputs {
		id := fmt.Sprintf("n-%x-%d", batch, i)
		nodes[i] = Node{ID: id, Input: input}
		expected[id] = true
	}
	matches := func(g dag.GraphSnapshot) bool {
		if !g.Sealed || len(g.Nodes) != len(nodes) {
			return false
		}
		seen := make(map[string]bool, len(nodes))
		for _, n := range g.Nodes {
			if !expected[n.ID] || seen[n.ID] {
				return false
			}
			seen[n.ID] = true
		}
		return true
	}
	for first := true; ; first = false {
		snapshot, fault, err := wire.Call[struct {
			Done  bool              `json:"done"`
			Graph dag.GraphSnapshot `json:"graph"`
		}](ctx, c, req)
		if err != nil {
			return run, err
		}
		if fault != nil && fault.Code == "not_found" && first {
			response, err := c.Call(ctx, Request{Capability: descriptor.Name, BindingID: descriptor.BindingID, RunID: run.RunID, Operation: "submit", Nodes: nodes})
			if err != nil {
				return run, err
			}
			if response.Error != nil && response.Error.Code != "already_exists" {
				if response.Error.Code == "invalid_input" || response.Error.Code == "invalid_graph" {
					run.Fault = response.Error
					return run, nil
				}
				return run, fmt.Errorf("graph submission: %s", response.Error.Code)
			}
			continue
		}
		if fault != nil {
			return run, fmt.Errorf("graph status: %s", fault.Code)
		}
		if !matches(snapshot.Graph) || snapshot.Done != snapshot.Graph.Done() {
			return run, fmt.Errorf("sealed graph identity conflict")
		}
		if snapshot.Graph.Done() {
			break
		}
		select {
		case <-ctx.Done():
			return run, ctx.Err()
		case <-time.After(time.Second):
		}
	}
	result, err := ReadSealedGraph(ctx, c, descriptor, key)
	if err != nil {
		return run, err
	}
	if result.Fault != nil {
		return run, fmt.Errorf("graph result: %s", result.Fault.Code)
	}
	if !matches(result.Graph.GraphSnapshot) {
		return run, fmt.Errorf("invalid sealed graph receipt")
	}
	return result, nil
}
