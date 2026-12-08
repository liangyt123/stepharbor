// Package cacheplugin assembles reusable cache policies on the shared runtime.
// It does not implement another cache backend or execution engine.
package cacheplugin

import (
	"context"
	"errors"
	"strconv"
	"time"

	"github.com/liangyt123/stepharbor/plugins/cache"
	ristrettostore "github.com/liangyt123/stepharbor/plugins/cache/ristretto"
	"github.com/liangyt123/stepharbor/src/scheduler"
)

// StoreConfig is the underlying typed Ristretto configuration.
type StoreConfig = ristrettostore.Config[cache.ScopedKey[int, string], [][]float32]

type vectorConfig struct {
	softTTL time.Duration
	store   StoreConfig
	loader  []ristrettostore.LoaderOption[int, string, [][]float32]
}

// Option customizes the preset before the underlying loader is built.
type Option func(*vectorConfig)

// WithTTL sets the soft and hard expiration boundaries.
func WithTTL(soft, hard time.Duration) Option {
	return func(c *vectorConfig) { c.softTTL, c.store.HardTTL = soft, hard }
}

// WithStoreConfig customizes the underlying store configuration.
func WithStoreConfig(configure func(*StoreConfig)) Option {
	if configure == nil {
		return nil
	}
	return func(c *vectorConfig) { configure(&c.store) }
}

// WithLoaderOptions forwards loader options after the preset defaults.
func WithLoaderOptions(options ...ristrettostore.LoaderOption[int, string, [][]float32]) Option {
	options = append([]ristrettostore.LoaderOption[int, string, [][]float32](nil), options...)
	return func(c *vectorConfig) { c.loader = append(c.loader, options...) }
}

// VersionedVectors caches immutable float32 vector lists by version and ID.
// Missing IDs are negative entries. Publish changed vectors under a new
// version. maxBytes bounds estimated vector cost, not process RSS.
func VersionedVectors(resources *scheduler.Resources, maxBytes int64, load func(context.Context, int, []string) (map[string][][]float32, error), options ...Option) (*ristrettostore.ScopedLoader[int, string, [][]float32], error) {
	cfg := vectorConfig{
		softTTL: time.Minute,
		store: StoreConfig{
			Key: func(k cache.ScopedKey[int, string]) string {
				return strconv.Itoa(k.Scope) + ":" + k.Key
			},
			Cost: func(v [][]float32) int64 {
				cost := int64(1)
				for _, vector := range v {
					cost += int64(len(vector)) * 4
				}
				return cost
			},
			HardTTL: 5 * time.Minute, MaxCost: maxBytes, NumCounters: 20000, BufferItems: 64,
		},
		loader: []ristrettostore.LoaderOption[int, string, [][]float32]{
			ristrettostore.WithMissingZero[int, string, [][]float32](true),
			ristrettostore.WithLoadResource[int, string, [][]float32](func(ctx context.Context, run func(context.Context) error) error {
				call := func() error { return run(ctx) }
				if scope := scheduler.ScopeFrom(ctx); scope != nil {
					return scope.Database(ctx, call)
				}
				if resources == nil {
					return call()
				}
				return resources.Database(ctx, call)
			}),
		},
	}
	for _, option := range options {
		if option == nil {
			return nil, errors.New("vectors: nil option")
		}
		option(&cfg)
	}
	return ristrettostore.NewScopedLoader(cfg.softTTL, load, cfg.store, cfg.loader...)
}
