// Package service exposes explicitly registered StepHarbor capabilities
// over a small transport-independent request contract.
package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
	"sync"

	"stepharbor"
	"stepharbor/src/dag"
)

const MaxRequest = 1 << 20
const MaxResponse = 8 << 20

type Node struct {
	ID        string          `json:"id"`
	Input     json.RawMessage `json:"input"`
	DependsOn []string        `json:"depends_on,omitempty"`
}

type Request struct {
	Operation  string `json:"operation"`
	Capability string `json:"capability,omitempty"`
	RunID      string `json:"run_id,omitempty"`
	Nodes      []Node `json:"nodes,omitempty"`
	Reason     string `json:"reason,omitempty"`
}

type Descriptor struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Kind        string          `json:"kind"`
	InputSchema json.RawMessage `json:"input_schema"`
	MaxNodes    int             `json:"max_nodes"`
	MaxParallel int             `json:"max_parallel"`
}

type Fault struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

type Response struct {
	Data  any    `json:"data,omitempty"`
	Error *Fault `json:"error,omitempty"`
}

func Failure(code, message string) Response {
	return Response{Error: &Fault{Code: code, Message: message}}
}

func Decode(r io.Reader, dst any) error {
	d := json.NewDecoder(r)
	d.DisallowUnknownFields()
	if err := d.Decode(dst); err != nil {
		return err
	}
	if d.Decode(new(any)) != io.EOF {
		return errors.New("service: trailing JSON")
	}
	return nil
}

type capability struct {
	descriptor Descriptor
	call       func(context.Context, Request) Response
}

// Registry never executes caller-provided code. Only application-registered
// typed handles are accessible. A single registry is one trust domain.
type Registry struct {
	mu    sync.RWMutex
	items map[string]capability
}

func NewRegistry() *Registry { return &Registry{items: make(map[string]capability)} }

func (r *Registry) Call(ctx context.Context, req Request) Response {
	r.mu.RLock()
	if req.Operation == "list" {
		items := make([]Descriptor, 0, len(r.items))
		for _, c := range r.items {
			items = append(items, c.descriptor)
		}
		r.mu.RUnlock()
		sort.Slice(items, func(i, j int) bool { return items[i].Name < items[j].Name })
		return Response{Data: items}
	}
	c, exists := r.items[req.Capability]
	r.mu.RUnlock()
	if !exists {
		return Failure("unknown_capability", "capability is not registered")
	}
	if req.Operation == "describe" {
		return Response{Data: c.descriptor}
	}
	if !dag.ValidID(req.RunID) && req.Operation != "validate" {
		return Failure("invalid_request", "run_id must be 1-128 lower-case ASCII letters, digits, underscores or hyphens")
	}
	return c.call(ctx, req)
}

// RegisterGraph adapts an existing typed GraphHandle. InputSchema documents
// the input; the strict Go decoder and validate callback enforce it. The
// descriptor limits are an admission ceiling, not a replacement for the
// GraphHandle's authoritative durable limits.
func RegisterGraph[Q, R any](registry *Registry, d Descriptor, h *stepharbor.GraphHandle[Q, R], validate func(Q) error) error {
	if registry == nil || h == nil || validate == nil || !dag.ValidID(d.Name) || d.Description == "" || len(d.Description) > 4096 || !json.Valid(d.InputSchema) || len(d.InputSchema) > 16384 {
		return errors.New("service: invalid registration")
	}
	if err := (dag.GraphSpec{ID: "validate", MaxNodes: d.MaxNodes, MaxParallel: d.MaxParallel}).Validate(); err != nil {
		return err
	}
	var schema map[string]any
	if err := json.Unmarshal(d.InputSchema, &schema); err != nil || schema == nil {
		return errors.New("service: input schema must be an object")
	}
	d.Kind = "dag"
	d.InputSchema = bytes.Clone(d.InputSchema)
	c := capability{descriptor: d, call: func(ctx context.Context, req Request) Response {
		switch req.Operation {
		case "validate", "submit", "create", "append":
			seen := map[string]bool{}
			if req.Operation == "append" {
				s, err := h.Snapshot(ctx, req.RunID)
				if err != nil {
					return graphError(err)
				}
				if s.Sealed {
					return graphError(dag.ErrGraphSealed)
				}
				for _, n := range s.Nodes {
					seen[n.ID] = true
				}
			}
			if len(req.Nodes) < 1 || len(seen)+len(req.Nodes) > d.MaxNodes {
				return Failure("invalid_graph", "node budget exceeded or empty batch")
			}
			nodes := make([]dag.Node[Q], 0, len(req.Nodes))
			for _, n := range req.Nodes {
				if !dag.ValidID(n.ID) || seen[n.ID] {
					return Failure("invalid_graph", "invalid or duplicate node ID")
				}
				parents := map[string]bool{}
				for _, p := range n.DependsOn {
					if !seen[p] || parents[p] {
						return Failure("invalid_graph", "dependencies must refer to distinct earlier nodes")
					}
					parents[p] = true
				}
				var input Q
				if len(n.Input) == 0 || bytes.Equal(bytes.TrimSpace(n.Input), []byte("null")) || Decode(bytes.NewReader(n.Input), &input) != nil || validate(input) != nil {
					return Failure("invalid_input", fmt.Sprintf("node %q has invalid input", n.ID))
				}
				seen[n.ID] = true
				nodes = append(nodes, dag.Node[Q]{ID: n.ID, Input: input, DependsOn: n.DependsOn})
			}
			var err error
			switch req.Operation {
			case "validate":
				return Response{Data: map[string]any{"valid": true, "nodes": len(nodes)}}
			case "submit":
				err = h.Submit(ctx, req.RunID, nodes)
			case "create":
				err = h.Create(ctx, req.RunID, nodes)
			case "append":
				err = h.Append(ctx, req.RunID, nodes)
			}
			if err != nil {
				return graphError(err)
			}
		case "seal":
			if err := h.Seal(ctx, req.RunID); err != nil {
				return graphError(err)
			}
		case "cancel":
			if req.Reason == "" || len(req.Reason) > 2048 {
				return Failure("invalid_request", "cancellation reason required (max 2048 bytes)")
			}
			if err := h.Cancel(ctx, req.RunID, req.Reason); err != nil {
				return graphError(err)
			}
		case "status", "result":
			s, err := h.Snapshot(ctx, req.RunID)
			if err != nil {
				return graphError(err)
			}
			if req.Operation == "status" {
				return Response{Data: map[string]any{"done": s.Done(), "graph": s}}
			}
			if !s.Done() {
				return Failure("not_ready", "graph is not sealed and terminal; query status")
			}
			result, err := h.Await(ctx, req.RunID)
			if err != nil {
				return graphError(err)
			}
			return Response{Data: result}
		default:
			return Failure("invalid_operation", "unsupported operation")
		}
		return Response{Data: map[string]any{"accepted": true, "run_id": req.RunID}}
	}}
	registry.mu.Lock()
	defer registry.mu.Unlock()
	if _, exists := registry.items[d.Name]; exists {
		return errors.New("service: duplicate capability")
	}
	registry.items[d.Name] = c
	return nil
}

func graphError(err error) Response {
	switch {
	case errors.Is(err, dag.ErrGraphExists):
		return Failure("already_exists", "reconcile the existing run_id")
	case errors.Is(err, dag.ErrGraphAbsent):
		return Failure("not_found", "graph not found")
	case errors.Is(err, dag.ErrGraphSealed):
		return Failure("graph_sealed", "graph is sealed")
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return Failure("interrupted", "request interrupted; reconcile run_id before retry")
	default:
		return Failure("operation_failed", "operation failed; reconcile run_id before retry")
	}
}
