# Cache plugin — choose by intent

[简体中文](README.zh-CN.md)

Choose the business behavior first. Import the root package `github.com/liangyt123/stepharbor/plugins/cache` for a custom read-through policy or one owned live resource; use the existing backend/preset directly for ready-made storage. There is no universal default backend.

| What do you need? | Recommended existing entry point | Required choices |
|---|---|---|
| Local immutable values, explicit get/put | `ristretto.New` | Positive cost budget; defaults for string keys, unit cost and TTL |
| Local query results, automatic loading and optional background refresh | `ristretto.NewScopedLoader` | Loader, scope/key encoding, TTLs, cost budget |
| Shared Redis read-through | `redis.New` + `WithLoad` | Redis client, loader, cache eligibility, prefix |
| Multi-level batch loading | `cache.NewBatchReader` with `cache.ScopedKey` | Authoritative batch loader, configured tiers |
| Already have a value store and want custom read-through | `cache.BindReader` | Load and storage Lookup/Fill policies |
| Keep one interpreter, model session or other live resource | `cache.BindReader` with Release | Loader, release callback |
| Versioned float32 vector lists | `vectors.VersionedVectors` | Versioned loader, cost budget |

Package names in the table are shorthand for import paths under this plugin; the actual Go package names are `ristrettostore`, `rediscache` and `cacheplugin` for the three subpackages. Do not construct SWR or Group manually for a ready-made scoped loader: it already assembles them.

## Common data-cache paths

For ordinary local values, use the existing Store directly. Only a positive cost budget is required for built-in string keys:

```go
// Import ristrettostore "github.com/liangyt123/stepharbor/plugins/cache/ristretto" and fmt.
// In a function returning error:
c, err := ristrettostore.New(ristrettostore.Config[string, int]{
    MaxCost: 100,
})
if err != nil {
    return err
}
defer c.Close()
c.Put("answer", 42)
if value, hit := c.Get("answer"); hit {
    fmt.Println(value)
}
c.Delete("answer")
```

Defaults: one-minute HardTTL, cost 1 per value, 20,000 admission counters and buffer size 64. MaxCost is the primary store's cost budget (entry units with the default Cost), not a strict total memory or live-entry bound; the existing short-lived shadow also retains a limited number of entries. Specify Cost for variable-size payloads and Key for other key types (including defined string types); override HardTTL and tuning fields only when needed. Put is best effort: asynchronous admission or eviction can cause a miss. Reuse the Store across requests and close it after users stop. See [default-contract tests](ristretto/defaults_test.go). For multiple typed namespaces sharing a single budget, use NewPool and BindRegion instead; see [Region tests](ristretto/region_test.go). No extra wrapper or backend is required.

For query results, use [ScopedLoader](ristretto/loader.go) with a function of shape `func(context.Context, S, []K) (map[K]V, error)`. Use a constant scope (for example an int with value 0) when there is no version or tenant. Set a unique key encoder, a positive soft TTL and MaxCost; zero HardTTL defaults to one minute, and the effective hard TTL must exceed the soft TTL; Cost defaults to one per value, and NumCounters/BufferItems use the shared defaults when omitted. The [executable loader test](ristretto/loader_test.go) demonstrates Get/GetMany and error handling. Start background refresh with `loader.Start(ctx)` or register the loader with App.Use with WithComponent(lifecycle.Manage(...)) before App.Start; merely constructing it does not start the refresh workers. Stop users before Close. Use `cache.ScopedKey` for scoped keys. Omitted keys are errors by default; `WithMissingZero[S, K, V](true)` enables negative caching and `WithMissingZero[S, K, V](false)` overrides a preset to restore strict errors. Do not cache mutable resources here.

For shared Redis use [New](redis/loader.go), supplying an existing client and eligibility predicate; set WithPrefix for a nonnil client. Add `WithLoad(load)` for single-key read-through. For batch tiers, omit this option and use `Tier()` directly; the BatchReader owns the authoritative loader. Defaults: one-minute TTL, 25ms cache timeout, key limit 128 bytes, value limit 16KiB. A nil client explicitly disables caching, not loading. See [Redis tests](redis/loader_test.go). Combine Redis and a local store through their existing Tier adapters and [BatchReader](batch.go) only if multi-level batch behavior is needed; no additional scheduler or store wrapper.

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

For a complete runnable example (including Load, Use, Delete, Close and error checks), see [ExampleBindReader_managed](example_test.go). Run `go test ./plugins/cache -run '^ExampleBindReader_managed$'` from the module root. A resident process must use an appropriately long-lived owner context, not a short request context.

The Reader owns one key and one resource in this mode. External Lookup, Fill and Delete policies are rejected. Load initializes the entry; Get is prohibited. Use holds exclusive ownership until its callback returns and does not load on a miss. Delete waits for active use and releases the matching key once. Delete the old key before loading another, so two live resources cannot overlap. Failed loads are not cached; the loader owns partial-resource cleanup. A successful load canceled before publication is released. Stop users and cancel ongoing loads before Close. Callbacks must not retain resources or reenter the Reader. Managed mode uses the existing scheduler lane; ordinary mode does not allocate managed state. Asynchronous value eviction cannot protect an active interpreter. Both math-discovery CLI and MCP use this Release policy.

## Versioned vector preset

Import `github.com/liangyt123/stepharbor/plugins/cache/vectors` (package `cacheplugin`). VersionedVectors assembles Ristretto, SWR, shared Batch and Operation execution, negative entries, and resource admission. It is not another cache implementation.

```go
loader, err := cacheplugin.VersionedVectors(
    runtime.Resources(), 32<<20, loadVectors,
)
```

Supply a function with signature func(context.Context, int, []string) (map[string][][]float32, error). The int is the data version; strings are stable vector-list IDs. Results are immutable, and omitted IDs are cached as empty entries. Publish changed vectors under a new version.

The plugin defaults to a one-minute soft TTL and a five-minute hard TTL. The explicit byte budget estimates vector payload cost, not total process memory. Register the returned loader using engine.WithManaged or App.Use with WithComponent(lifecycle.Manage(...)). Stop foreground users before Close; Close also joins refresh workers. Fresh hits bypass resource admission; foreground and background loads share the supplied database coordinator. A nil coordinator disables the extra lane for unscoped callers.

See the Postmatch example for complete assembly. The lower-level packages in this plugin are available when custom TTL, cost or key policies are needed.

Customize the preset with `WithTTL(soft, hard)`, `WithStoreConfig(func(*StoreConfig))`, and `WithLoaderOptions(...)`. Loader options are applied after preset defaults; an explicit refresh rate of zero disables stale-hit refresh sampling. Omitted options retain existing behavior.

## Advanced customization

Use [SWR](swr.go), [BatchReader](batch.go), [Group](flight.go), and the typed backend stores directly only when composing a different real policy. Start with the recommended entry point; change only the parameters your workload needs. TTL and cost limits are not guarantees of process RSS. Resource ownership and background refresh are separate semantics, not interchangeable cache modes.

### Optional lower tiers

Keep `GetMany(ctx, scope, keys)` unchanged. Pass `ristrettostore.WithTiers(tier)` to `NewScopedLoader`, or wrap it in `cacheplugin.WithLoaderOptions(ristrettostore.WithTiers(tier))` for versioned vectors. The tier uses `cache.ScopedKey[S,K]`; the compiler infers type arguments from the tier. Other typed loader options require explicit type arguments when they cannot be inferred. `WithCacheError[S,K,V](observe)` reports recoverable tier failures. Passing no tiers resets preset tiers. Each tier owns its TTL and lifecycle; use immutable versioned values or accept independent expiry. Refresh bypasses tier lookups, and lower-tier hits do not acquire database permits.

## Python content middleware

Use Python 3.11+ with the standalone stdlib module in this directory.
Create one Cache per run in a trusted private workspace on a local filesystem.
Supply JSON dependencies including upstream content hashes and relevant versions.

```python
from stepharbor_cache import Cache, checksum

cache = Cache(workspace, {"epoch": 1, "measure": 2})
result = cache.through("measure", [checksum(source)], measure, validate=check)
cache.artifact("export", [result, format_version], destination, render)
```

Use leaf callbacks only. They run under a striped process lock and must not
reenter the cache. Validators must be pure and reject invalid data with
ValueError. Exceptions and null results are never published. The caller owns
retention and supplies trusted output paths. In the same cache workspace,
`artifact` serializes writes to the same destination across processes, even for
different inputs and on cache hits. Shared destinations keep the last writer's
file; use a distinct destination for each artifact you need to keep. The
callback must finish writing before returning. Do not use a symlink as the
destination file or write to it concurrently outside the cache.
JSON results and file artifacts are cached separately, even for identical
node names and inputs. For a low-level lookup, pass `representation="value"`
or `representation="artifact"` to `cache.key`. On upgrade, old result rows
are not reused because their representation is ambiguous. Existing blobs
and job claims are retained; `cache.key(node, inputs)` keeps the previous
unqualified identity for job claims.

Use manifest and intact to verify files. claim(key, reuse, create) checks
existing identities outside the write transaction, then atomically registers a
new identity if reuse returns None. Keep create short and start actual work only
after a new claim returns.
