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

	"github.com/liangyt123/stepharbor"
	"github.com/liangyt123/stepharbor/src/dag"
	"github.com/liangyt123/stepharbor/src/queue"
	"github.com/liangyt123/stepharbor/src/service/wire"
)

const MaxRequest = wire.MaxRequest
const MaxResponse = wire.MaxResponse

type Node = wire.Node
type Request = wire.Request
type Descriptor = wire.Descriptor
type Fault = wire.Fault
type Response = wire.Response

func Failure(code, message string) Response { return wire.Failure(code, message) }

func Decode(r io.Reader, dst any) error { return wire.Decode(r, dst) }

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
			items = append(items, cloneDescriptor(c.descriptor))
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
	if req.BindingID != "" && req.BindingID != c.descriptor.BindingID {
		return Failure("binding_changed", "registered capability binding has changed; do not resume the previous run")
	}
	if req.Operation == "describe" {
		return Response{Data: cloneDescriptor(c.descriptor)}
	}
	if !dag.ValidID(req.RunID) && req.Operation != "validate" {
		return Failure("invalid_request", "run_id must be 1-128 lower-case ASCII letters, digits, underscores or hyphens")
	}
	return c.call(ctx, req)
}

func cloneDescriptor(d Descriptor) Descriptor {
	d.InputSchema = bytes.Clone(d.InputSchema)
	d.Operations = append([]string(nil), d.Operations...)
	return d
}

func validDescriptor(d Descriptor) bool {
	if !dag.ValidID(d.Name) || d.Description == "" || len(d.Description) > 4096 || !json.Valid(d.InputSchema) || len(d.InputSchema) > 16384 {
		return false
	}
	var schema map[string]any
	return json.Unmarshal(d.InputSchema, &schema) == nil && schema != nil
}

func (r *Registry) register(c capability) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.items == nil {
		r.items = make(map[string]capability)
	}
	if _, exists := r.items[c.descriptor.Name]; exists {
		return errors.New("service: duplicate capability")
	}
	r.items[c.descriptor.Name] = c
	return nil
}

// InputError marks an intentionally public, non-sensitive validation diagnostic.
// Validators must use fixed messages; arbitrary internal errors remain private.
type InputError string

func (e InputError) Error() string { return string(e) }

func decodeInput[Q any](raw json.RawMessage, validate func(Q) error) (Q, string) {
	var input Q
	if len(raw) == 0 || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return input, "input is required and cannot be null"
	}
	if err := Decode(bytes.NewReader(raw), &input); err != nil {
		return input, "invalid JSON or argument types; check input_schema and unknown fields"
	}
	if err := validate(input); err != nil {
		var public InputError
		if errors.As(err, &public) {
			return input, public.Error()
		}
		return input, "input does not match registered capability"
	}
	return input, ""
}

// RegisterGraph adapts an existing typed GraphHandle. InputSchema documents
// the input; the strict Go decoder and validate callback enforce it.
// Descriptor limits must match the authoritative durable binding limits.
func RegisterGraph[Q, R any](registry *Registry, d Descriptor, h *stepharbor.GraphHandle[Q, R], validate func(Q) error) error {
	if registry == nil || h == nil || validate == nil || !validDescriptor(d) {
		return errors.New("service: invalid registration")
	}
	if err := (dag.GraphSpec{ID: "validate", MaxNodes: d.MaxNodes, MaxParallel: d.MaxParallel}).Validate(); err != nil {
		return err
	}
	if limits := h.Limits(); d.MaxNodes != limits.MaxNodes || d.MaxParallel != limits.MaxParallel {
		return errors.New("service: descriptor limits must match graph binding")
	}
	d.BindingID = h.RunID("service-binding")
	d.Kind = "dag"
	d.Operations = []string{"validate", "submit", "create", "append", "seal", "status", "partial_result", "result", "cancel"}
	d = cloneDescriptor(d)
	c := capability{descriptor: d, call: func(ctx context.Context, req Request) Response {
		if len(req.Input) != 0 {
			return Failure("invalid_request", "graph capabilities require nodes, not input")
		}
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
				input, message := decodeInput(n.Input, validate)
				if message != "" {
					return Failure("invalid_input", fmt.Sprintf("node %q: %s", n.ID, message))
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
		case "partial_result":
			result, err := h.PartialResult(ctx, req.RunID)
			if err != nil {
				return graphError(err)
			}
			return Response{Data: result}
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
	return registry.register(c)
}

func graphError(err error) Response {
	switch {
	case errors.Is(err, dag.ErrGraphExists):
		return Failure("already_exists", "reconcile the existing run_id")
	case errors.Is(err, queue.ErrJobNotFound), errors.Is(err, dag.ErrGraphAbsent):
		return Failure("not_found", "graph not found")
	case errors.Is(err, queue.ErrJobFailed):
		return Failure("job_failed", "execution failed; inspect status")
	case errors.Is(err, queue.ErrJobCancelled):
		return Failure("job_cancelled", "execution cancelled; inspect status")
	case errors.Is(err, dag.ErrGraphSealed):
		return Failure("graph_sealed", "graph is sealed")
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return Failure("interrupted", "request interrupted; reconcile run_id before retry")
	default:
		return Failure("operation_failed", "operation failed; reconcile run_id before retry")
	}
}
