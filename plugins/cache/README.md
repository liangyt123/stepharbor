# Cache plugin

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

## Managed single-resource cache

Use `cache.NewResource(release)` for one long-lived, exclusively borrowed
resource, for example an interpreter session. `Load(ctx, load)` fills an
empty entry once; `Use(ctx, fn)` borrows it without starting a load on a miss.
`Delete(ctx)` waits for active use/load before releasing the resource and
leaves the cache empty. `Close()` permanently closes it after users have
stopped. A failed load is not cached; the loader owns partial-resource cleanup.
Callbacks must not reenter the cache or retain a borrowed value. The cache
uses the existing scheduler.Lanes admission primitive; execution capacity
and resource identity remain caller policies. This is not an LFU or TTL
store: asynchronous Ristretto value admission/eviction cannot protect an
active interpreter process. Ordinary immutable values still use the existing
stores. The math-discovery CLI and MCP service both use this resource cache.
