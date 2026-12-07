package cache

import (
	"context"
	"errors"

	"stepharbor/src/scheduler"
)

var ErrResourceClosed = errors.New("cache: resource closed")

// Resource caches one exclusively used resource, such as an interpreter.
// Unlike asynchronous value stores, it never disposes of a resource while a
// borrower is using it. Construct with NewResource; callbacks must not retain
// the value or reenter this cache. All access shares one scheduler lane.
type Resource[V any] struct {
	lane            *scheduler.Lanes[struct{}]
	value           V
	present, closed bool
	release         func(V)
}

func NewResource[V any](release func(V)) *Resource[V] {
	if release == nil {
		panic("cache: resource release required")
	}
	return &Resource[V]{lane: scheduler.NewLanes(map[struct{}]int{{}: 1}), release: release}
}

// Load fills a miss once. A failed load is not cached; the loader owns any
// partial resource on failure. A successful load transfers ownership to r.
func (r *Resource[V]) Load(ctx context.Context, load func(context.Context) (V, error)) error {
	return r.lane.Do(ctx, struct{}{}, func() error {
		if r.closed {
			return ErrResourceClosed
		}
		if r.present {
			return nil
		}
		v, err := load(ctx)
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			r.release(v)
			return err
		}
		r.value, r.present = v, true
		return nil
	})
}

// Use runs fn exclusively on a cached value. A miss never starts a load.
// The bool distinguishes a miss from an attempted callback.
func (r *Resource[V]) Use(ctx context.Context, fn func(V) error) (hit bool, err error) {
	err = r.lane.Do(ctx, struct{}{}, func() error {
		if r.closed {
			return ErrResourceClosed
		}
		if !r.present {
			return nil
		}
		hit = true
		return fn(r.value)
	})
	return
}

// Delete waits for active use/load, releases the resource once, and permits
// a later Load. Cancellation before admission leaves it untouched.
func (r *Resource[V]) Delete(ctx context.Context) error {
	return r.lane.Do(ctx, struct{}{}, func() error {
		r.clear()
		return nil
	})
}

func (r *Resource[V]) clear() {
	if r.present {
		v := r.value
		var zero V
		r.value, r.present = zero, false
		r.release(v)
	}
}

// Close permanently stops admission and releases the resource. Call after
// stopping users and cancelling ongoing loads; it waits for active callbacks.
func (r *Resource[V]) Close() {
	_ = r.lane.Do(context.Background(), struct{}{}, func() error {
		r.closed = true
		r.clear()
		return nil
	})
}
