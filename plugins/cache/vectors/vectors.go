// Package cacheplugin assembles reusable cache policies on the shared runtime.
// It does not implement another cache backend or execution engine.
package cacheplugin

import (
	"context"
	"strconv"
	"time"

	ristrettostore "stepharbor/plugins/cache/ristretto"
	"stepharbor/src/scheduler"
)

// VersionedVectors caches immutable float32 vector lists by version and ID.
// Missing IDs are negative entries. Publish changed vectors under a new
// version. maxBytes bounds estimated vector cost, not process RSS.
func VersionedVectors(resources *scheduler.Resources, maxBytes int64, load func(context.Context, int, []string) (map[string][][]float32, error)) (*ristrettostore.ScopedLoader[int, string, [][]float32], error) {
	return ristrettostore.NewScopedLoader(time.Minute, load,
		ristrettostore.Config[ristrettostore.ScopedKey[int, string], [][]float32]{
			Key: func(k ristrettostore.ScopedKey[int, string]) string {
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
		}, ristrettostore.WithMissingZero(), ristrettostore.WithLoadResource(
			func(ctx context.Context, run func(context.Context) error) error {
				call := func() error { return run(ctx) }
				if scope := scheduler.ScopeFrom(ctx); scope != nil {
					return scope.Database(ctx, call)
				}
				return resources.Database(ctx, call)
			},
		))
}
