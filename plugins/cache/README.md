# Cache plugin — choose by intent

[简体中文](README.zh-CN.md)

Choose the business behavior first. Import the root package `stepharbor/plugins/cache` for a custom read-through policy or one owned live resource; use the existing backend/preset directly for ready-made storage. There is no universal default backend.

| What do you need? | Recommended existing entry point | Required choices |
|---|---|---|
| Local immutable values, explicit get/put | `ristretto.NewPool` + `BindRegion` | Pool counters/buffer/cost budget, TTL and cost function |
| Local query results, automatic loading and optional background refresh | `ristretto.NewScopedLoader` | Loader, scope/key encoding, TTLs, cost budget |
| Shared Redis read-through | `redis.NewLoader` | Redis client, loader, cache eligibility, prefix |
| Multi-level batch loading | `cache.NewBatchReader` / `NewScopedReader` | Authoritative batch loader, configured tiers |
| Already have a value store and want custom read-through | `cache.BindReader` | Load and storage Lookup/Fill policies |
| Keep one interpreter, model session or other live resource | `cache.BindReader` with Release | Loader, release callback |
| Versioned float32 vector lists | `vectors.VersionedVectors` | Versioned loader, cost budget |

Package names in the table are shorthand for import paths under this plugin; the actual Go package names are `ristrettostore`, `rediscache` and `cacheplugin` for the three subpackages. Do not construct SWR or Group manually for a ready-made scoped loader: it already assembles them.

## Common data-cache paths

For a local cache you fill explicitly, the existing typed Region combines a shared pool budget with per-region TTL and cost. Example for immutable integers, with an illustrative entry-cost budget of 100 (not a byte or RSS guarantee):

```go
// Import ristrettostore "stepharbor/plugins/cache/ristretto", time and fmt.
// Example fragment in a function returning error.
pool, err := ristrettostore.NewPool(ristrettostore.PoolConfig{
    NumCounters: 1000, MaxCost: 100, BufferItems: 64,
    IgnoreInternalCost: true,
})
if err != nil {
    return err
}
defer pool.Close()
region := ristrettostore.BindRegion(pool, ristrettostore.RegionPolicy[int]{
    TTL:  time.Minute,
    Cost: func(string, int) int64 { return 1 },
})
region.Put("answer", 42) // best effort; may not be admitted
if value, hit := region.Get("answer"); hit {
    fmt.Println(value)
}
```

See [Region tests](ristretto/region_test.go) for exact construction, Get/Put/Delete and cleanup. Reuse the pool/region across requests; the example shows owner-level setup and teardown. Put is asynchronous admission, not a guaranteed stored hit. Stop users before closing the pool. Do not add Wait on every hot-path read/write.

For query results, use [ScopedLoader](ristretto/loader.go) with a function of shape `func(context.Context, S, []K) (map[K]V, error)`. Use a constant scope (for example an int with value 0) when there is no version or tenant. Set a unique key encoder, a cost function, positive hard/soft TTLs, MaxCost, NumCounters and BufferItems. The [executable loader test](ristretto/loader_test.go) demonstrates Get/GetMany and error handling. Start background refresh with `loader.Start(ctx)` or register the loader with App.Manage before App.Start; merely constructing it does not start the refresh workers. Stop users before Close. Without a special missing-value option, omitted keys are errors. Do not cache mutable resources here.

For shared Redis use [NewLoader](redis/loader.go), supplying an existing client, authoritative load function and eligibility predicate; set WithPrefix for a nonnil client. Defaults: one-minute TTL, 25ms cache timeout, key limit 128 bytes, value limit 16KiB. A nil client explicitly disables caching, not loading. See [Redis tests](redis/loader_test.go). Combine Redis and a local store through their existing Tier adapters and [BatchReader](batch.go) only if multi-level batch behavior is needed; no additional scheduler or store wrapper.

## Custom policy and one live resource

The existing `cache.BindReader(cache.ReadPolicy[K, V]{...})` is the
single-key read-through entry point. In ordinary mode it has no storage backend by default: without Lookup and Fill it only calls the authoritative loader. K must be comparable, like the
other keyed cache contracts. Ordinary value readers use Lookup, Load,
Fill and optionally Delete; Get returns the value and does not acquire
a resource lane. Load warms the key, Use consumes an existing hit
without loading on a miss, and Delete invokes the configured policy
(or returns an error when no delete policy is configured). Ordinary
readers do not own their external storage, so Close is a no-op.

For an exclusively borrowed resource, select managed mode by providing
Load and Release in the same ReadPolicy:

```go
reader := cache.BindReader(cache.ReadPolicy[struct{}, *Session]{
    Load:    openSession,
    Release: (*Session).Close,
})
```

For a complete runnable example (including Load, Use, Delete, Close and error checks), see [ExampleBindReader_managed](example_test.go). Run `go test ./plugins/cache -run '^ExampleBindReader_managed External
Lookup, Fill and Delete policies are rejected. Load initializes the
entry through the same read-through path. Get is prohibited; Use
holds exclusive ownership until its callback returns. Delete waits
for active use and releases the matching key once. Delete the old
key before loading another, so two live resources cannot overlap.
Failed loads are not cached; the loader owns partial-resource cleanup.
A successful load canceled before publication is released. Close stops
managed admission and disposes of the resource; stop users and cancel
ongoing loads first. Callbacks must not retain resources or reenter the
Reader. Managed mode uses the existing scheduler.Lanes primitive;
ordinary mode does not allocate managed state. This is not an LFU or
TTL store: asynchronous value eviction cannot protect an active
interpreter. Both math-discovery CLI and MCP bind this same Reader
with the Release policy.
` from the module root. A resource's loader may depend on a longer-lived owner context; do not tie a resident process to a short request context. The Reader owns one key and one resource in this mode. External
Lookup, Fill and Delete policies are rejected. Load initializes the
entry through the same read-through path. Get is prohibited; Use
holds exclusive ownership until its callback returns. Delete waits
for active use and releases the matching key once. Delete the old
key before loading another, so two live resources cannot overlap.
Failed loads are not cached; the loader owns partial-resource cleanup.
A successful load canceled before publication is released. Close stops
managed admission and disposes of the resource; stop users and cancel
ongoing loads first. Callbacks must not retain resources or reenter the
Reader. Managed mode uses the existing scheduler.Lanes primitive;
ordinary mode does not allocate managed state. This is not an LFU or
TTL store: asynchronous value eviction cannot protect an active
interpreter. Both math-discovery CLI and MCP bind this same Reader
with the Release policy.


## Versioned vector preset

Import `stepharbor/plugins/cache/vectors` (package `cacheplugin`). VersionedVectors assembles Ristretto, SWR, shared Batch and Operation execution, negative entries, and resource admission. It is not another cache implementation.

```go
loader, err := cacheplugin.VersionedVectors(
    runtime.Resources(), 32<<20, loadVectors,
)
```

Supply a function with signature func(context.Context, int, []string) (map[string][][]float32, error). The int is the data version; strings are stable vector-list IDs. Results are immutable, and omitted IDs are cached as empty entries. Publish changed vectors under a new version.

The plugin defaults to a one-minute soft TTL and a five-minute hard TTL. The explicit byte budget estimates vector payload cost, not total process memory. Register the returned loader using engine.WithManaged or App.Manage. Stop foreground users before Close; Close also joins refresh workers. Fresh hits bypass resource admission; foreground and background loads share the supplied database coordinator. A nil coordinator disables the extra lane for unscoped callers.

See the Postmatch example for complete assembly. The lower-level packages in this plugin are available when custom TTL, cost or key policies are needed.

Customize the preset with `WithTTL(soft, hard)`, `WithStoreConfig(func(*StoreConfig))`, and `WithLoaderOptions(...)`. Loader options are applied after preset defaults; an explicit refresh rate of zero disables stale-hit refresh sampling. Omitted options retain existing behavior.

## Advanced customization

Use [SWR](swr.go), [BatchReader](batch.go), [Group](flight.go), and the typed backend stores directly only when composing a different real policy. Start with the recommended entry point; change only the parameters your workload needs. TTL and cost limits are not guarantees of process RSS. Resource ownership and background refresh are separate semantics, not interchangeable cache modes.
