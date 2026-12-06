// Package matching composes typed candidate retrieval and ranking strategies.
// The package does not own persistence, caches, models or business policy.
package matching

import (
	"context"
	"errors"

	"stepharbor/src/workflow"
)

// Recall retrieves candidates for the input.
type Recall[F, C any] func(context.Context, F) ([]C, error)

// Coarse filters and ranks candidates into the result representation.
type Coarse[F, C, R any] func(F, []C) []R

// Refine can batch-load extra data and apply the final ranking policy.
type Refine[F, R any] func(context.Context, F, []R) ([]R, error)

// Matcher composes a recall strategy, a cheap ranking stage, and a final
// ranking stage. All types are inferred by New. Strategies must be safe for
// concurrent calls if a Matcher is shared across goroutines.
type Matcher[F, C, R any] struct {
	recall Recall[F, C]
	coarse Coarse[F, C, R]
	steps  []Refine[F, R]
}

// New constructs a matcher. A nil refine stage returns the coarse results.
func New[F, C, R any](recall Recall[F, C], coarse Coarse[F, C, R], refine Refine[F, R]) Matcher[F, C, R] {
	if recall == nil || coarse == nil {
		panic("matching: recall and coarse strategies are required")
	}
	m := Matcher[F, C, R]{recall: recall, coarse: coarse}
	if refine != nil {
		m.steps = []Refine[F, R]{refine}
	}
	return m
}

// RankerConfig declares an ordered candidate pipeline. Callbacks must be
// concurrency-safe when the resulting matcher is shared.
type RankerConfig[F, R any] struct {
	Retrieve Recall[F, R]
	Steps    []Refine[F, R]
}

// BuildRanker validates a configuration before constructing a reusable matcher.
func BuildRanker[F, R any](cfg RankerConfig[F, R]) (Matcher[F, R, R], error) {
	if cfg.Retrieve == nil {
		return Matcher[F, R, R]{}, errors.New("matching: retrieval strategy is required")
	}
	for _, step := range cfg.Steps {
		if step == nil {
			return Matcher[F, R, R]{}, errors.New("matching: nil pipeline step")
		}
	}
	return NewRanker(cfg.Retrieve, cfg.Steps...), nil
}

// NewRanker builds a matching pipeline for retrieval that already returns
// typed candidates. Steps run in order, for example eligibility filtering,
// reranking and diversification. Omit steps to use retrieval results as-is.
func NewRanker[F, R any](retrieve Recall[F, R], steps ...Refine[F, R]) Matcher[F, R, R] {
	if retrieve == nil {
		panic("matching: retrieval strategy is required")
	}
	pipeline := Matcher[F, R, R]{
		recall: retrieve,
		coarse: func(_ F, results []R) []R { return results },
		steps:  make([]Refine[F, R], 0, len(steps)),
	}
	for _, step := range steps {
		if step != nil {
			pipeline.steps = append(pipeline.steps, step)
		}
	}
	return pipeline
}

// Match evaluates the strategies in order. Errors stop the pipeline;
// partial results are never returned as successful matches. A refine
// strategy must not retain borrowed candidates without copying them.
func (m Matcher[F, C, R]) Match(ctx context.Context, features F) ([]R, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	candidates, err := m.recall(ctx, features)
	if err != nil {
		return nil, err
	}
	if err = ctx.Err(); err != nil {
		return nil, err
	}
	results := m.coarse(features, candidates)
	if err = ctx.Err(); err != nil {
		return nil, err
	}
	for _, step := range m.steps {
		if len(results) == 0 {
			break
		}
		results, err = step(ctx, features, results)
		if err != nil {
			return nil, err
		}
		if err = ctx.Err(); err != nil {
			return nil, err
		}
	}
	return results, nil
}

// WorkflowStep adapts a matching pipeline into a durable workflow step.
// Intermediate candidates remain local to the call; only apply's state is
// persisted after the step completes.
func WorkflowStep[S, F, C, R any](next []string, matcher Matcher[F, C, R], features func(S) F, apply func(S, []R) S) workflow.Step[S] {
	return workflow.Step[S]{Next: append([]string(nil), next...), Run: func(ctx context.Context, _ workflow.StepContext, state S) (workflow.Outcome[S], error) {
		if features == nil || apply == nil {
			return workflow.Outcome[S]{}, errors.New("matching: workflow feature projection and state update are required")
		}
		results, err := matcher.Match(ctx, features(state))
		if err != nil {
			return workflow.Outcome[S]{}, err
		}
		return workflow.Continue(apply(state, results)), nil
	}}
}
