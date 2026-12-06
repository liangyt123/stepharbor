package workflow

import (
	"context"
	"fmt"
)

// LinearStep is a named, retryable state transformation. Use Spec directly
// for branches, async waits, or transactional effects.
type LinearStep[S any] struct {
	Name string
	Run  func(context.Context, S) (S, error)
}

// Linear builds an ordinary durable Plan from an ordered list of steps.
// Every step is a checkpoint boundary by default; no replay-safe inlining
// is inferred. The caller must provide stable names and a version.
func Linear[S, R any](name, version string, result func(S) R, steps ...LinearStep[S]) (*Plan[S, R], error) {
	if len(steps) == 0 {
		return nil, fmt.Errorf("workflow: linear plan requires steps")
	}
	stages := make([]Stage[S], 0, len(steps))
	for _, step := range steps {
		if step.Run == nil {
			return nil, fmt.Errorf("workflow: linear step %q requires a handler", step.Name)
		}
		run := step.Run
		stages = append(stages, Do(step.Name, func(ctx context.Context, state S) (Outcome[S], error) {
			state, err := run(ctx, state)
			if err != nil {
				return Outcome[S]{}, err
			}
			return Continue(state), nil
		}))
	}
	return Flow(name, version, result, stages...)
}
