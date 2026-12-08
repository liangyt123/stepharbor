// Package ristrettostore adapts Ristretto to the typed cache.SWR callbacks.
package ristrettostore

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"time"

	"github.com/dgraph-io/ristretto"

	"github.com/liangyt123/stepharbor/plugins/cache"
)

// Config sets the backing-store policy. Callbacks may run concurrently;
// eviction and rejection callbacks must not reenter the store. MaxCost is
// required. Built-in string keys use their own encoding by default; other key types
// require Key. An omitted Cost counts entries, not bytes. Zero HardTTL uses
// one minute; zero counter and buffer settings use NewPool defaults.
type Config[K comparable, V any] struct {
	Key         func(K) string
	Cost        func(V) int64
	HardTTL     time.Duration
	MaxCost     int64
	NumCounters int64
	BufferItems int64
	// ShadowTTL defaults to 250ms; set it negative to disable the shadow.
	ShadowTTL time.Duration
	// ShadowMaxEntries defaults to 8192; set it negative to disable the shadow.
	ShadowMaxEntries int64
	OnReject         func()
	OnEvict          func()
}

// Store is a cost-bounded SWR backend. Keys must encode uniquely, and
// stored values are shared by reference and should be treated as immutable.
type Store[K comparable, V any] struct {
	config            Config[K, V]
	cache             *ristretto.Cache
	writes            sync.Mutex
	shadow            sync.Map
	shadowTTL         time.Duration
	stop              chan struct{}
	cleanerDone       chan struct{}
	closeOnce         sync.Once
	rejected, evicted atomic.Int64
	shadowCount       atomic.Int64
}

type shadowEntry[V any] struct {
	entry   cache.Entry[V]
	expires time.Time
	deleted bool
}

func hardTTL(ttl time.Duration) time.Duration {
	if ttl == 0 {
		return time.Minute
	}
	return ttl
}

// New creates a typed backend with a minimum cost of one per entry.
func New[K comparable, V any](cfg Config[K, V]) (*Store[K, V], error) {
	if cfg.MaxCost <= 0 || cfg.HardTTL < 0 {
		return nil, errors.New("ristretto store: positive cost budget and nonnegative TTL are required")
	}
	if cfg.Key == nil {
		if _, ok := any(*new(K)).(string); !ok {
			return nil, errors.New("ristretto store: non-string keys require a key encoder")
		}
		cfg.Key = func(key K) string { return any(key).(string) }
	}
	if cfg.Cost == nil {
		cfg.Cost = func(V) int64 { return 1 }
	}
	cfg.HardTTL = hardTTL(cfg.HardTTL)
	if cfg.ShadowTTL == 0 {
		cfg.ShadowTTL = 250 * time.Millisecond
	}
	if cfg.ShadowMaxEntries == 0 {
		cfg.ShadowMaxEntries = 8192
	}
	if cfg.ShadowTTL > cfg.HardTTL {
		cfg.ShadowTTL = cfg.HardTTL
	}
	s := &Store[K, V]{config: cfg, shadowTTL: cfg.ShadowTTL}
	pool, err := NewPool(PoolConfig{
		NumCounters: cfg.NumCounters, MaxCost: cfg.MaxCost, BufferItems: cfg.BufferItems,
		IgnoreInternalCost: true, OnReject: s.reject, OnEvict: s.evict,
	})
	if err != nil {
		return nil, err
	}
	s.cache = pool.cache
	if cfg.ShadowTTL > 0 {
		s.stop = make(chan struct{})
		s.cleanerDone = make(chan struct{})
		go s.cleanShadow()
	}
	return s, nil
}

func (s *Store[K, V]) Lookup(key K) (cache.Entry[V], bool) {
	primary, found := s.cache.Get(s.config.Key(key))
	var primaryEntry cache.Entry[V]
	if found {
		primaryEntry = primary.(cache.Entry[V])
	}
	if shadow, ok := s.loadShadow(key); ok {
		if shadow.deleted && (!found || !shadow.entry.Loaded.Before(primaryEntry.Loaded)) {
			return cache.Entry[V]{}, false
		}
		if !shadow.deleted && (!found || !shadow.entry.Loaded.Before(primaryEntry.Loaded)) {
			return shadow.entry, s.withinTTL(shadow.entry)
		}
	}
	if !found {
		return cache.Entry[V]{}, false
	}
	return primaryEntry, s.withinTTL(primaryEntry)
}

// Get reads a value without exposing its internal load timestamp.
func (s *Store[K, V]) Get(key K) (V, bool) {
	entry, ok := s.Lookup(key)
	if !ok {
		var zero V
		return zero, false
	}
	return entry.Value, true
}

// Put submits one value using the same admission path as batch fills. A true
// result is best effort, not a guarantee of admission or future hits.
func (s *Store[K, V]) Put(key K, value V) bool {
	return s.put(key, value, time.Now())
}

func (s *Store[K, V]) withinTTL(entry cache.Entry[V]) bool {
	age := time.Since(entry.Loaded)
	return age >= 0 && age < s.config.HardTTL
}

func (s *Store[K, V]) loadShadow(key K) (*shadowEntry[V], bool) {
	value, ok := s.shadow.Load(key)
	if !ok {
		return nil, false
	}
	entry := value.(*shadowEntry[V])
	if time.Now().Before(entry.expires) {
		return entry, true
	}
	if s.shadow.CompareAndDelete(key, value) {
		s.shadowCount.Add(-1)
	}
	return nil, false
}

func (s *Store[K, V]) saveShadow(key K, entry *shadowEntry[V]) bool {
	if s.shadowTTL <= 0 || s.config.ShadowMaxEntries < 0 {
		return false
	}
	for {
		current, loaded := s.shadow.Load(key)
		if !loaded {
			if s.shadowCount.Add(1) > s.config.ShadowMaxEntries {
				s.shadowCount.Add(-1)
				return false
			}
			if _, loaded = s.shadow.LoadOrStore(key, entry); !loaded {
				return true
			}
			s.shadowCount.Add(-1)
			continue
		}
		old := current.(*shadowEntry[V])
		if entry.entry.Loaded.Before(old.entry.Loaded) {
			return false
		}
		if s.shadow.CompareAndSwap(key, current, entry) {
			return true
		}
	}
}

func (s *Store[K, V]) cleanShadow() {
	ticker := time.NewTicker(s.shadowTTL)
	defer ticker.Stop()
	defer close(s.cleanerDone)
	for {
		select {
		case <-s.stop:
			return
		case now := <-ticker.C:
			s.shadow.Range(func(key, value any) bool {
				entry := value.(*shadowEntry[V])
				if !now.Before(entry.expires) {
					if s.shadow.CompareAndDelete(key, value) {
						s.shadowCount.Add(-1)
					}
				}
				return true
			})
		}
	}
}

// Tier adapts this store to cache.BatchReader. The reader decides the tier
// order; the store contributes only bounded local lookup and fill callbacks.
func (s *Store[K, V]) Tier() cache.BatchTier[K, V] {
	return cache.BatchTier[K, V]{
		Lookup: func(_ context.Context, keys []K) (map[K]V, error) {
			values := make(map[K]V, len(keys))
			for _, key := range keys {
				if entry, ok := s.Lookup(key); ok {
					values[key] = entry.Value
				}
			}
			return values, nil
		},
		Fill: func(_ context.Context, values map[K]V) error {
			keys := make([]K, 0, len(values))
			for key := range values {
				keys = append(keys, key)
			}
			s.Store(keys, values, time.Now())
			return nil
		},
	}
}

// Store queues eligible writes and exposes them during asynchronous admission
// through the shadow. Older loads cannot replace newer values or tombstones.
func (s *Store[K, V]) Store(keys []K, values map[K]V, loaded time.Time) {
	for _, key := range keys {
		s.put(key, values[key], loaded)
	}
}

func (s *Store[K, V]) put(key K, value V, loaded time.Time) bool {
	entry := cache.Entry[V]{Value: value, Loaded: loaded}
	if !s.withinTTL(entry) {
		return false
	}
	cost := max(1, s.config.Cost(entry.Value))
	if cost > s.config.MaxCost || !s.storeEntry(key, entry, cost) {
		s.reject()
		return false
	}
	return true
}

func (s *Store[K, V]) storeEntry(key K, entry cache.Entry[V], cost int64) bool {
	encoded := s.config.Key(key)
	s.writes.Lock()
	defer s.writes.Unlock()

	now := time.Now()
	remaining := s.config.HardTTL - now.Sub(entry.Loaded)
	if remaining <= 0 {
		return true
	}
	if shadow, ok := s.loadShadow(key); ok && entry.Loaded.Before(shadow.entry.Loaded) {
		return true
	}
	if existing, ok := s.cache.Get(encoded); ok && entry.Loaded.Before(existing.(cache.Entry[V]).Loaded) {
		return true
	}
	if !s.cache.SetWithTTL(encoded, entry, cost, remaining) {
		return false
	}
	s.saveShadow(key, &shadowEntry[V]{entry: entry, expires: now.Add(min(s.shadowTTL, remaining))})
	return true
}

// Delete installs a short tombstone before asynchronously removing the local
// Ristretto entry, so reads cannot resurrect a value during the delete window.
func (s *Store[K, V]) Delete(key K) {
	encoded := s.config.Key(key)
	s.writes.Lock()
	defer s.writes.Unlock()

	now := time.Now()
	shadowed := s.saveShadow(key, &shadowEntry[V]{entry: cache.Entry[V]{Loaded: now}, expires: now.Add(s.shadowTTL), deleted: true})
	s.cache.Del(encoded)
	if !shadowed {
		s.cache.Wait()
	}
}

func (s *Store[K, V]) MaxCost() int64 { return s.config.MaxCost }

// Close releases the backend after the caller has stopped all cache users.
func (s *Store[K, V]) Close() {
	s.closeOnce.Do(func() {
		if s.stop != nil {
			close(s.stop)
			<-s.cleanerDone
		}
		s.cache.Close()
	})
}

func (s *Store[K, V]) reject() {
	s.rejected.Add(1)
	if s.config.OnReject != nil {
		s.config.OnReject()
	}
}

func (s *Store[K, V]) evict() {
	s.evicted.Add(1)
	if s.config.OnEvict != nil {
		s.config.OnEvict()
	}
}

func (s *Store[K, V]) Stats() (rejected, evicted int64) {
	if s == nil {
		return 0, 0
	}
	return s.rejected.Load(), s.evicted.Load()
}
