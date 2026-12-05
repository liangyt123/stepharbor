package batch

import "context"

// Projection reads distinct keys in order. Clone optionally copies mutable
// result data when a batch shares a key across callers.
type Projection[K comparable, R any] struct {
	Read  func(context.Context, []K) []Result[R]
	Clone func(R) R
}

// MapProjection converts repository results into a common result type.
func MapProjection[K comparable, V, R any](read func(context.Context, []K) Outcome[V], project func(V) R, clone func(R) R) Projection[K, R] {
	return Projection[K, R]{
		Read: func(ctx context.Context, keys []K) []Result[R] {
			values := read(ctx, keys).Results
			results := make([]Result[R], len(values))
			for i, v := range values {
				results[i] = Result[R]{Value: project(v.Value), Err: v.Err}
			}
			return results
		},
		Clone: clone,
	}
}

// ProjectionRouter shares one declaration between direct and grouped reads.
// Keys are deduplicated only within a projection. Returned mutable values
// must be cloned by the projection when shared.
type ProjectionRouter[S comparable, K comparable, Q, R any] struct {
	resolve func(Q) (S, K)
	routes  map[S]Projection[K, R]
}

func NewProjectionRouter[S comparable, K comparable, Q, R any](resolve func(Q) (S, K), routes map[S]Projection[K, R]) ProjectionRouter[S, K, Q, R] {
	copied := make(map[S]Projection[K, R], len(routes))
	for k, v := range routes {
		copied[k] = v
	}
	return ProjectionRouter[S, K, Q, R]{resolve: resolve, routes: copied}
}

func (r ProjectionRouter[S, K, Q, R]) Single(ctx context.Context, req Q) (R, error) {
	var zero R
	if err := ctx.Err(); err != nil {
		return zero, err
	}
	stage, key := r.resolve(req)
	route := r.routes[stage]
	if route.Read == nil {
		return zero, ErrConfig
	}
	results := route.Read(ctx, []K{key})
	if len(results) != 1 {
		return zero, ErrResultCount
	}
	return results[0].Value, results[0].Err
}

func (r ProjectionRouter[S, K, Q, R]) Batch(ctx context.Context, requests []Q) Outcome[R] {
	results := make([]Result[R], len(requests))
	if len(requests) == 1 {
		results[0].Value, results[0].Err = r.Single(ctx, requests[0])
		return Outcome[R]{Results: results}
	}
	groups := make(map[S][]int)
	order := make([]S, 0, len(r.routes))
	for i, req := range requests {
		stage, _ := r.resolve(req)
		if r.routes[stage].Read == nil {
			results[i].Err = ErrConfig
			continue
		}
		if _, exists := groups[stage]; !exists {
			order = append(order, stage)
		}
		groups[stage] = append(groups[stage], i)
	}
	for _, stage := range order {
		ordinals := groups[stage]
		route := r.routes[stage]
		keys := make([]K, 0, len(ordinals))
		index := make(map[K]int, len(ordinals))
		positions := make([]int, len(ordinals))
		for i, ordinal := range ordinals {
			_, key := r.resolve(requests[ordinal])
			pos, exists := index[key]
			if !exists {
				pos = len(keys)
				index[key] = pos
				keys = append(keys, key)
			}
			positions[i] = pos
		}
		values := route.Read(ctx, keys)
		for i, ordinal := range ordinals {
			if len(values) != len(keys) {
				results[ordinal].Err = ErrResultCount
				continue
			}
			value := values[positions[i]]
			if route.Clone != nil {
				value.Value = route.Clone(value.Value)
			}
			results[ordinal] = value
		}
	}
	return Outcome[R]{Results: results}
}
