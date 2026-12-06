package cache

import "context"

// BatchLoader is the cache contract consumed by recommendation and data
// pipelines. Production can inject ScopedLoader; applications can inject a
// deterministic in-memory loader without constructing cache backends.
type BatchLoader[S comparable, K comparable, V any] interface {
	GetMany(context.Context, S, []K) (map[K]V, error)
}

// ScopedKey keeps tenant or catalog versions in the cache key namespace.
type ScopedKey[S, K comparable] struct {
	Scope S
	Key   K
}

// ReadPolicy binds lookup, authoritative load and optional fill once.
type ReadPolicy[K, V any] struct {
	Lookup func(context.Context, K) (V, bool)
	Load   func(context.Context, K) (V, error)
	Fill   func(context.Context, K, V)
}

type Reader[K, V any] struct {
	policy ReadPolicy[K, V]
}

func BindReader[K, V any](policy ReadPolicy[K, V]) *Reader[K, V] {
	return &Reader[K, V]{policy: policy}
}

// Get never fills a failed load.
func (r *Reader[K, V]) Get(ctx context.Context, key K) (V, error) {
	if r.policy.Lookup != nil {
		if value, ok := r.policy.Lookup(ctx, key); ok {
			return value, nil
		}
	}
	value, err := r.policy.Load(ctx, key)
	if err == nil && r.policy.Fill != nil {
		r.policy.Fill(ctx, key, value)
	}
	return value, err
}
