package ristrettostore

import (
	"sync/atomic"
	"time"
)

// RegionPolicy binds the storage and ownership rules of one typed namespace.
// Clone is optional, and when supplied isolates caller-owned mutable values
// on both reads and writes. Track counts actual lookups, not skipped reads.
type RegionPolicy[V any] struct {
	TTL   time.Duration
	Cost  func(string, V) int64
	Allow func(V) bool
	Clone func(V) V
	Track bool
}

type RegionStats struct {
	Hits, Misses int64
}

// Region shares its pool's budget while owning its own policy and counters.
type Region[V any] struct {
	namespace Namespace[V]
	policy    RegionPolicy[V]
	hits      atomic.Int64
	misses    atomic.Int64
}

func BindRegion[V any](pool *Pool, policy RegionPolicy[V]) *Region[V] {
	if policy.TTL <= 0 || policy.Cost == nil {
		panic("ristretto: region requires TTL and cost")
	}
	return &Region[V]{namespace: Bind[V](pool), policy: policy}
}

func (r *Region[V]) Get(key string) (V, bool) {
	value, ok := r.namespace.Get(key)
	if r.policy.Track {
		if ok {
			r.hits.Add(1)
		} else {
			r.misses.Add(1)
		}
	}
	if ok && r.policy.Clone != nil {
		value = r.policy.Clone(value)
	}
	return value, ok
}

// Put is asynchronous, like Namespace.SetWithTTL. Admission rejection is
// not a load failure, and a disallowed value does not replace an old entry.
func (r *Region[V]) Put(key string, value V) bool {
	if r.policy.Allow != nil && !r.policy.Allow(value) {
		return false
	}
	if r.policy.Clone != nil {
		value = r.policy.Clone(value)
	}
	return r.namespace.SetWithTTL(key, value, r.policy.Cost(key, value), r.policy.TTL)
}

func (r *Region[V]) Delete(key string) { r.namespace.Delete(key) }

func (r *Region[V]) Stats() RegionStats {
	return RegionStats{Hits: r.hits.Load(), Misses: r.misses.Load()}
}
