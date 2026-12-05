// Package cache provides typed cache policy and request coalescing primitives.
package cache

import (
	"context"
	"sync"
	"sync/atomic"
)

// Flight is a shared load result. Only the caller that acquired ownership
// through Claim may complete it. Wait does not cancel the shared operation.
type Flight[K comparable, V any] struct {
	key      K
	done     chan struct{}
	value    V
	err      error
	doneOnce atomic.Bool
}

func (f *Flight[K, V]) Key() K { return f.key }

func (f *Flight[K, V]) Wait(ctx context.Context) (V, error) {
	select {
	case <-ctx.Done():
		var zero V
		return zero, ctx.Err()
	case <-f.done:
		return f.value, f.err
	}
}

// Group coalesces concurrent loads by key. The zero value is ready to use.
type Group[K comparable, V any] struct {
	flights sync.Map
}

func (g *Group[K, V]) Claim(key K) (*Flight[K, V], bool) {
	f := &Flight[K, V]{key: key, done: make(chan struct{})}
	actual, loaded := g.flights.LoadOrStore(key, f)
	if loaded {
		return actual.(*Flight[K, V]), false
	}
	return f, true
}

// Complete publishes a result once. A stale owner cannot delete a newer flight.
func (g *Group[K, V]) Complete(f *Flight[K, V], value V, err error) {
	if !f.doneOnce.CompareAndSwap(false, true) {
		return
	}
	f.value, f.err = value, err
	if g.flights.CompareAndDelete(f.key, f) {
		close(f.done)
	}
}
