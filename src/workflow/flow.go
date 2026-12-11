package workflow

import (
	"context"
	"fmt"

	"github.com/liangyt123/stepharbor/src/codec"
)

// Stage names one durable graph step. Edges are inferred from the order in
// Flow, but explicit early completion and asynchronous outcomes are retained.
type Stage[S any] struct {
	name string
	step Step[S]
}

// To declares the allowed successors of this stage. Calling To without
// successors ends the path here. A handler with multiple successors uses
// GoTo to choose one, or Complete to finish early.
func (stage Stage[S]) To(successors ...string) Stage[S] {
	stage.step.Next = append([]string{}, successors...)
	return stage
}

// Do declares a business handler that does not need engine metadata.
func Do[S any](name string, run func(context.Context, S) (Outcome[S], error)) Stage[S] {
	var step Step[S]
	if run != nil {
		step.Run = func(ctx context.Context, _ StepContext, s S) (Outcome[S], error) {
			return run(ctx, s)
		}
	}
	return Stage[S]{name: name, step: step}
}

// Transform declares a state transformation that advances to the next stage.
// It uses the same durable boundary as Do, without explicit Outcome handling.
func Transform[S any](name string, run func(context.Context, S) (S, error)) Stage[S] {
	if run == nil {
		return Do[S](name, nil)
	}
	return Do(name, func(ctx context.Context, s S) (Outcome[S], error) {
		state, err := run(ctx, s)
		if err != nil {
			return Outcome[S]{}, err
		}
		return Continue(state), nil
	})
}

// Compute declares a replay-safe state transformation without an independent
// checkpoint requirement. The handler must have no external side effects and
// must tolerate rerunning from the preceding durable checkpoint, sharing
// one attempt and timeout, and passing state without a codec round trip.
// Computation must be deterministic for the same state, including on retry.
// Ordinary Transform and Do keep their durable boundaries.
func Compute[S any](name string, run func(context.Context, S) (S, error)) Stage[S] {
	stage := Transform(name, run)
	stage.step.ReplaySafe = true
	return stage
}

// Await declares an asynchronous stage using the existing callback contract.
// Handlers retain access to the issued key and step metadata.
func Await[S any](name string, async Async[S]) Stage[S] {
	return Stage[S]{name: name, step: Step[S]{Async: &async}}
}

// Flow builds a durable graph starting at the first stage. Stages advance to
// the next declaration unless they specify successors with To. Each stage
// keeps its checkpoint boundary unless explicitly declared with Compute.
func Flow[S, R any](recordCodec codec.RecordCodec, name, version string, result func(S) R, stages ...Stage[S]) (*Plan[S, R], error) {
	if len(stages) == 0 {
		return nil, fmt.Errorf("workflow: flow requires stages")
	}
	steps := make(map[string]Step[S], len(stages))
	for i, stage := range stages {
		if _, ok := steps[stage.name]; ok {
			return nil, fmt.Errorf("workflow: duplicate stage %q", stage.name)
		}
		step := stage.step
		if step.Next == nil && i+1 < len(stages) {
			step.Next = []string{stages[i+1].name}
		}
		steps[stage.name] = step
	}
	return Build(Spec[S, R]{Codec: recordCodec, Name: name, Version: version, Start: stages[0].name, Steps: steps, Result: result})
}
