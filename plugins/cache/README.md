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
