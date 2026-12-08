package ristrettostore

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"slices"
	"time"

	"github.com/liangyt123/stepharbor/plugins/cache"
	"github.com/liangyt123/stepharbor/src/operation"
)

type loaderConfig[S, K comparable, V any] struct {
	buffer         int
	timeout        time.Duration
	workers        int
	batchSize      int
	batchWait      time.Duration
	refreshRate    float64
	refreshRateSet bool
	missingZero    bool
	resource       operation.ResourcePolicy
	tiers          []cache.BatchTier[cache.ScopedKey[S, K], V]
	onCacheError   func(error)
}

type LoaderOption[S, K comparable, V any] func(*loaderConfig[S, K, V])

func WithRefresh[S, K comparable, V any](buffer int, timeout time.Duration) LoaderOption[S, K, V] {
	return func(c *loaderConfig[S, K, V]) { c.buffer, c.timeout = buffer, timeout }
}

// WithRefreshScheduling controls background refresh sampling, concurrency,
// and cross-request batching. A rate of 1 refreshes every stale hit.
func WithRefreshScheduling[S, K comparable, V any](workers, batchSize int, batchWait time.Duration, rate float64) LoaderOption[S, K, V] {
	return func(c *loaderConfig[S, K, V]) {
		c.workers, c.batchSize, c.batchWait, c.refreshRate = workers, batchSize, batchWait, rate
		c.refreshRateSet = true
	}
}

// WithLoadResource shares resource admission for cache misses and refreshes.
func WithLoadResource[S, K comparable, V any](policy operation.ResourcePolicy) LoaderOption[S, K, V] {
	return func(c *loaderConfig[S, K, V]) { c.resource = policy }
}

// WithMissingZero selects whether missing results become negative cache entries.
// False preserves strict missing-key errors and overrides preset defaults.
func WithMissingZero[S, K comparable, V any](enabled bool) LoaderOption[S, K, V] {
	return func(c *loaderConfig[S, K, V]) { c.missingZero = enabled }
}

// WithTiers configures lower cache levels in lookup order. Passing no tiers
// removes preset tiers. Each tier owns its TTL and lifecycle.
func WithTiers[S, K comparable, V any](tiers ...cache.BatchTier[cache.ScopedKey[S, K], V]) LoaderOption[S, K, V] {
	tiers = slices.Clone(tiers)
	return func(c *loaderConfig[S, K, V]) { c.tiers = tiers }
}

// WithCacheError observes recoverable lower-tier failures.
func WithCacheError[S, K comparable, V any](observe func(error)) LoaderOption[S, K, V] {
	return func(c *loaderConfig[S, K, V]) { c.onCacheError = observe }
}

// ScopedLoader owns the cost-bounded backing store, SWR, in-flight loads,
// refresh lifecycle and statistics. A caller supplies only its scope and keys.
type ScopedLoader[S, K comparable, V any] struct {
	backend *Store[cache.ScopedKey[S, K], V]
	swr     *cache.SWR[cache.ScopedKey[S, K], V]
}

func NewScopedLoader[S, K comparable, V any](
	softTTL time.Duration,
	load func(context.Context, S, []K) (map[K]V, error),
	cfg Config[cache.ScopedKey[S, K], V],
	options ...LoaderOption[S, K, V],
) (*ScopedLoader[S, K, V], error) {
	cfg.HardTTL = hardTTL(cfg.HardTTL)
	opt := loaderConfig[S, K, V]{buffer: 64, timeout: 2 * time.Second}
	for _, option := range options {
		if option == nil {
			return nil, errors.New("cache: nil loader option")
		}
		option(&opt)
	}
	if load == nil || softTTL <= 0 || softTTL > cfg.HardTTL || opt.buffer < 1 || opt.timeout <= 0 || opt.workers < 0 || opt.batchSize < 0 || opt.batchWait < 0 || math.IsNaN(opt.refreshRate) || opt.refreshRate < 0 || opt.refreshRate > 1 {
		return nil, errors.New("cache: invalid scoped loader options")
	}
	for _, tier := range opt.tiers {
		if tier.Lookup == nil && tier.Fill == nil {
			return nil, errors.New("cache: empty cache tier")
		}
	}
	backend, err := New(cfg)
	if err != nil {
		return nil, err
	}
	swr := cache.NewSWR(cache.Options[cache.ScopedKey[S, K], V]{
		Policy:           cache.Policy{SoftTTL: softTTL, HardTTL: cfg.HardTTL},
		RefreshBuffer:    opt.buffer,
		RefreshTimeout:   opt.timeout,
		RefreshWorkers:   opt.workers,
		RefreshBatchSize: opt.batchSize,
		RefreshBatchWait: opt.batchWait,
		RefreshRate:      opt.refreshRate,
		RefreshRateSet:   opt.refreshRateSet,
		LoadResource:     opt.resource,
		Tiers:            opt.tiers,
		OnCacheError:     opt.onCacheError,
		Lookup:           backend.Lookup,
		Store:            backend.Store,
		Load: func(ctx context.Context, keys []cache.ScopedKey[S, K]) (map[cache.ScopedKey[S, K]]V, error) {
			// Refresh batching can combine requests from different scopes. Keep
			// each backing load scoped while still letting the worker pool batch
			// and schedule those refreshes together.
			byScope := make(map[S][]K)
			for _, key := range keys {
				byScope[key.Scope] = append(byScope[key.Scope], key.Key)
			}
			result := make(map[cache.ScopedKey[S, K]]V, len(keys))
			for scope, ids := range byScope {
				values, err := load(ctx, scope, ids)
				if err != nil {
					return nil, err
				}
				for _, id := range ids {
					if value, ok := values[id]; ok || opt.missingZero {
						result[cache.ScopedKey[S, K]{Scope: scope, Key: id}] = value
					}
				}
			}
			return result, nil
		},
	})
	return &ScopedLoader[S, K, V]{backend: backend, swr: swr}, nil
}

func (c *ScopedLoader[S, K, V]) GetMany(ctx context.Context, scope S, ids []K) (map[K]V, error) {
	var buffer [32]cache.ScopedKey[S, K]
	keys := buffer[:0]
	for _, id := range ids {
		keys = append(keys, cache.ScopedKey[S, K]{Scope: scope, Key: id})
	}
	result := make(map[K]V, len(ids))
	if err := c.swr.Fetch(ctx, keys, func(key cache.ScopedKey[S, K], value V) {
		result[key.Key] = value
	}); err != nil {
		return nil, err
	}
	return result, nil
}

func (c *ScopedLoader[S, K, V]) Get(ctx context.Context, scope S, id K) (V, error) {
	return c.swr.Get(ctx, cache.ScopedKey[S, K]{Scope: scope, Key: id})
}

func (c *ScopedLoader[S, K, V]) MaxCost() int64 { return c.backend.MaxCost() }

// Start implements lifecycle.Managed and starts background refresh.
func (c *ScopedLoader[S, K, V]) Start(ctx context.Context) error { return c.swr.Start(ctx) }
func (c *ScopedLoader[S, K, V]) Run(ctx context.Context)         { c.swr.Run(ctx) }

// Close joins refresh workers before closing the backing store. Callers
// must stop foreground cache users before closing the loader.
func (c *ScopedLoader[S, K, V]) Close() {
	c.swr.Close()
	c.backend.Close()
}

type LoaderStats struct {
	cache.SWRStats
	Rejected, Evicted int64
}

func (c *ScopedLoader[S, K, V]) Stats() LoaderStats {
	if c == nil {
		return LoaderStats{}
	}
	rejected, evicted := c.backend.Stats()
	return LoaderStats{SWRStats: c.swr.Stats(), Rejected: rejected, Evicted: evicted}
}

// WriteMetrics keeps the established cache monitoring schema.
func (c *ScopedLoader[S, K, V]) WriteMetrics(out io.Writer, name string) {
	s := c.Stats()
	fmt.Fprintf(out, "%s_requests_total{result=\"fresh\"} %d\n", name, s.Fresh)
	fmt.Fprintf(out, "%s_requests_total{result=\"stale\"} %d\n", name, s.Stale)
	fmt.Fprintf(out, "%s_requests_total{result=\"miss\"} %d\n", name, s.Miss)
	fmt.Fprintf(out, "%s_refresh_sampled_out_total %d\n", name, s.RefreshSampledOut)
	fmt.Fprintf(out, "%s_sql_batches_total %d\n", name, s.Loads)
	fmt.Fprintf(out, "%s_load_errors_total %d\n", name, s.LoadErrors)
	fmt.Fprintf(out, "%s_refresh_dropped_total %d\n", name, s.RefreshDropped)
	fmt.Fprintf(out, "%s_rejected_total %d\n", name, s.Rejected)
	fmt.Fprintf(out, "%s_evicted_total %d\n", name, s.Evicted)
}
