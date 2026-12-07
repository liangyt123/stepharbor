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

## Read-through policy and managed resources

The existing `cache.BindReader(cache.ReadPolicy[K, V]{...})` is the
single-key read-through entry point; K must be comparable, like the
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

The Reader owns one key and one resource in this mode. External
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
