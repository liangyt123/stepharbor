package cache

import (
	"context"
	"errors"
	"slices"
)

// BatchTier is one optional cache level. Implementations own their storage,
// TTL, serialization, and synchronization. Cache failures are reported and
// treated as misses; the authoritative Load error is returned to the caller.
type BatchTier[K comparable, V any] struct {
	Lookup func(context.Context, []K) (map[K]V, error)
	Fill   func(context.Context, map[K]V) error
}

// BatchPolicy composes any number of cache levels with an authoritative loader.
// A tier hit fills all preceding tiers, while an authoritative load fills all
// tiers. It contains no storage or lock implementation and is easy to mock.
type BatchPolicy[K comparable, V any] struct {
	Tiers        []BatchTier[K, V]
	Load         func(context.Context, []K) (map[K]V, error)
	OnCacheError func(error)
}

type BatchReader[K comparable, V any] struct{ policy BatchPolicy[K, V] }

func NewBatchReader[K comparable, V any](policy BatchPolicy[K, V]) (*BatchReader[K, V], error) {
	if policy.Load == nil {
		return nil, errors.New("cache: batch reader requires an authoritative loader")
	}
	for _, tier := range policy.Tiers {
		if tier.Lookup == nil && tier.Fill == nil {
			return nil, errors.New("cache: empty cache tier")
		}
	}
	policy.Tiers = slices.Clone(policy.Tiers)
	return &BatchReader[K, V]{policy: policy}, nil
}

func (r *BatchReader[K, V]) GetMany(ctx context.Context, keys []K) (map[K]V, error) {
	result := make(map[K]V, len(keys))
	seen := make(map[K]bool, len(keys))
	pending := make([]K, 0, len(keys))
	for _, key := range keys {
		if !seen[key] {
			seen[key] = true
			pending = append(pending, key)
		}
	}
	if len(pending) == 0 {
		return result, nil
	}
	for i, tier := range r.policy.Tiers {
		if tier.Lookup == nil || len(pending) == 0 {
			continue
		}
		values, err := tier.Lookup(ctx, pending)
		if err != nil {
			r.cacheError(err)
			continue
		}
		found := make(map[K]V, len(values))
		misses := make([]K, 0, len(pending))
		for _, key := range pending {
			if value, ok := values[key]; ok {
				result[key], found[key] = value, value
			} else {
				misses = append(misses, key)
			}
		}
		pending = misses
		for earlier := i - 1; earlier >= 0 && len(found) > 0; earlier-- {
			if fill := r.policy.Tiers[earlier].Fill; fill != nil {
				if err := fill(ctx, found); err != nil {
					r.cacheError(err)
				}
			}
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if len(pending) > 0 {
		values, err := r.load(ctx, pending)
		if err != nil {
			return nil, err
		}
		for key, value := range values {
			result[key] = value
		}
	}
	return result, nil
}

// load bypasses tier lookups; it is also used by authoritative refresh.
func (r *BatchReader[K, V]) load(ctx context.Context, keys []K) (map[K]V, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	values, err := r.policy.Load(ctx, keys)
	if err != nil {
		return nil, err
	}
	loaded := make(map[K]V, len(keys))
	for _, key := range keys {
		if value, ok := values[key]; ok {
			loaded[key] = value
		}
	}
	for i := len(r.policy.Tiers) - 1; i >= 0 && len(loaded) > 0; i-- {
		if fill := r.policy.Tiers[i].Fill; fill != nil {
			if err := fill(ctx, loaded); err != nil {
				r.cacheError(err)
			}
		}
	}
	return loaded, nil
}

func (r *BatchReader[K, V]) cacheError(err error) {
	if r.policy.OnCacheError != nil {
		r.policy.OnCacheError(err)
	}
}
