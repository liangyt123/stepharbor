package cache

import (
	"context"
	"errors"

	"github.com/liangyt123/stepharbor/src/scheduler"
)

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
// Release selects an owned, single-entry resource cache. In that mode the
// Reader owns storage, so external Lookup, Fill and Delete are prohibited.
// A successful load transfers ownership; a failed load owns its own cleanup.
// The caller must not retain a borrowed resource or reenter its Reader.
type ReadPolicy[K comparable, V any] struct {
	Lookup  func(context.Context, K) (V, bool)
	Load    func(context.Context, K) (V, error)
	Fill    func(context.Context, K, V)
	Delete  func(context.Context, K) error
	Release func(V)
}

var ErrResourceClosed = errors.New("cache: resource closed")

// Only managed readers allocate ownership state and acquire a lane.
type ownedEntry[K comparable, V any] struct {
	lane            *scheduler.Lanes[struct{}]
	key             K
	value           V
	present, closed bool
}

type Reader[K comparable, V any] struct {
	policy ReadPolicy[K, V]
	owned  *ownedEntry[K, V]
}

func BindReader[K comparable, V any](policy ReadPolicy[K, V]) *Reader[K, V] {
	r := &Reader[K, V]{policy: policy}
	if policy.Release != nil {
		if policy.Load == nil || policy.Lookup != nil || policy.Fill != nil || policy.Delete != nil {
			panic("cache: managed reader requires Load and Release without external storage")
		}
		r.owned = &ownedEntry[K, V]{lane: scheduler.NewLanes(map[struct{}]int{{}: 1})}
		r.policy.Lookup = func(_ context.Context, key K) (V, bool) {
			if r.owned.present && r.owned.key == key {
				return r.owned.value, true
			}
			var zero V
			return zero, false
		}
		r.policy.Fill = func(_ context.Context, key K, value V) {
			r.owned.key, r.owned.value, r.owned.present = key, value, true
		}
	}
	return r
}

// Get never fills a failed load. Owned resources must be borrowed with Use;
// Get cannot leak an unprotected resource reference.
func (r *Reader[K, V]) Get(ctx context.Context, key K) (V, error) {
	if r.owned != nil {
		var zero V
		return zero, errors.New("cache: managed reader requires Use")
	}
	return r.read(ctx, key)
}

func (r *Reader[K, V]) read(ctx context.Context, key K) (V, error) {
	if r.policy.Lookup != nil {
		if value, ok := r.policy.Lookup(ctx, key); ok {
			return value, nil
		}
	}
	value, err := r.policy.Load(ctx, key)
	if err == nil {
		if r.owned != nil && ctx.Err() != nil {
			r.policy.Release(value)
			var zero V
			return zero, ctx.Err()
		}
		if r.policy.Fill != nil {
			r.policy.Fill(ctx, key, value)
		}
	}
	return value, err
}

func (r *Reader[K, V]) access(ctx context.Context, fn func() error) error {
	if r.owned == nil {
		return fn()
	}
	return r.owned.lane.Do(ctx, struct{}{}, func() error {
		if r.owned.closed {
			return ErrResourceClosed
		}
		return fn()
	})
}

// Load explicitly warms a key using the same read-through policy as Get.
// A managed reader holds one key at a time. Delete that key before loading
// a different key, so even initialization cannot overlap two live resources.
func (r *Reader[K, V]) Load(ctx context.Context, key K) error {
	return r.access(ctx, func() error {
		if r.owned != nil && r.owned.present && r.owned.key != key {
			return errors.New("cache: delete the owned key before loading another")
		}
		_, err := r.read(ctx, key)
		return err
	})
}

// Use consumes a cached hit without loading on a miss. In managed mode the
// resource remains owned and exclusively borrowed until fn returns.
func (r *Reader[K, V]) Use(ctx context.Context, key K, fn func(V) error) (hit bool, err error) {
	err = r.access(ctx, func() error {
		if r.policy.Lookup == nil {
			return nil
		}
		value, ok := r.policy.Lookup(ctx, key)
		if !ok {
			return nil
		}
		hit = true
		return fn(value)
	})
	return
}

// Delete invalidates one key. Managed deletion waits for active borrows;
// external value stores use their configured Delete policy.
func (r *Reader[K, V]) Delete(ctx context.Context, key K) error {
	return r.access(ctx, func() error {
		if r.owned != nil {
			if r.owned.present && r.owned.key == key {
				r.clear()
			}
			return nil
		}
		if r.policy.Delete == nil {
			return errors.New("cache: no delete policy")
		}
		return r.policy.Delete(ctx, key)
	})
}

func (r *Reader[K, V]) clear() {
	if r.owned.present {
		v := r.owned.value
		var key K
		var zero V
		r.owned.key, r.owned.value, r.owned.present = key, zero, false
		r.policy.Release(v)
	}
}

// Close releases owned resources and stops managed admission permanently.
// Stop users first; Close waits for active callbacks. Ordinary Readers do
// not own external storage, so their Close is a no-op.
func (r *Reader[K, V]) Close() {
	if r.owned != nil {
		_ = r.owned.lane.Do(context.Background(), struct{}{}, func() error {
			r.owned.closed = true
			r.clear()
			return nil
		})
	}
}
