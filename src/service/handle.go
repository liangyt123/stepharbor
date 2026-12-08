package service

import (
	"context"
	"errors"

	"github.com/liangyt123/stepharbor"
	"github.com/liangyt123/stepharbor/src/queue"
	"github.com/liangyt123/stepharbor/src/service/wire"
)

// RegisterHandle exposes a typed Task, Workflow, Search, Tree or FanOut
// binding without creating another scheduler. The caller declares the
// kind for discovery; actual execution semantics belong to the handle.
func RegisterHandle[Q, R any](registry *Registry, d Descriptor, h *stepharbor.Handle[Q, R], validate func(Q) error) error {
	if registry == nil || h == nil || validate == nil || !validDescriptor(d) || d.MaxNodes != 0 || d.MaxParallel != 0 {
		return errors.New("service: invalid handle registration")
	}
	switch d.Kind {
	case "task", "workflow", "search", "tree", "fanout":
	default:
		return errors.New("service: invalid handle kind")
	}
	d.BindingID = h.JobID("service-binding")
	d.Operations = []string{"validate", "submit", "status", "result", "cancel"}
	d = cloneDescriptor(d)
	return registry.register(capability{descriptor: d, call: func(ctx context.Context, req Request) Response {
		if len(req.Nodes) != 0 {
			return wire.Failure("invalid_request", "ordinary capabilities require input, not nodes")
		}
		switch req.Operation {
		case "validate", "submit":
			input, message := decodeInput(req.Input, validate)
			if message != "" {
				return wire.Failure("invalid_input", message)
			}
			if req.Operation == "validate" {
				return Response{Data: map[string]any{"valid": true}}
			}
			// Reconcile duplicates consistently, including backends with
			// different unique-constraint errors. The store still owns
			// atomic rejection of simultaneous submissions.
			if _, err := h.Status(ctx, req.RunID); err == nil {
				return wire.Failure("already_exists", "reconcile the existing run_id")
			} else if !errors.Is(err, queue.ErrJobNotFound) {
				return graphError(err)
			}
			if err := h.Submit(ctx, req.RunID, input); err != nil {
				// A lost response can also mean a successful commit.
				if _, inspectErr := h.Status(ctx, req.RunID); inspectErr == nil {
					return wire.Failure("already_exists", "reconcile the existing run_id")
				}
				return graphError(err)
			}
		case "status", "result":
			s, err := h.Status(ctx, req.RunID)
			if err != nil {
				return graphError(err)
			}
			done := s.State == queue.JobDone || s.State == queue.JobFailed || s.State == queue.JobCancelled
			if req.Operation == "status" {
				return Response{Data: map[string]any{"done": done, "job": s}}
			}
			switch s.State {
			case queue.JobDone:
				value, err := h.Await(ctx, req.RunID)
				if err != nil {
					return graphError(err)
				}
				return Response{Data: map[string]any{"value": value}}
			case queue.JobFailed:
				return graphError(queue.ErrJobFailed)
			case queue.JobCancelled:
				return graphError(queue.ErrJobCancelled)
			default:
				return wire.Failure("not_ready", "execution is not terminal; query status")
			}
		case "cancel":
			if req.Reason == "" || len(req.Reason) > 2048 {
				return wire.Failure("invalid_request", "cancellation reason required (max 2048 bytes)")
			}
			if err := h.Cancel(ctx, req.RunID, req.Reason); err != nil {
				return graphError(err)
			}
		default:
			return wire.Failure("invalid_operation", "operation not supported for this capability")
		}
		return Response{Data: map[string]any{"accepted": true, "run_id": req.RunID}}
	}})
}
