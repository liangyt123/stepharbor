# Extension guide

[简体中文](EXTENSIONS.zh-CN.md) · [Application API](APPLICATION.md) · [Architecture](../ARCHITECTURE.md)

Use Task, Flow, Search, Tree or FanOut for domain code. Extend execution policy through the application facade rather than constructing a second engine. Go fragments omit imports and some application definitions; see extension_contract_test.go and src/middleware for executable contracts.

## 1. Middleware

The example uses the backend factory `plugins/storage/sqlite` (package sqlite)
and `plugins/codec/record` (package record), not root-package storage constructors.

Global Config.Middleware wraps plan-specific middleware in declaration order. Each handler invocation can be retried; an observed success is not a committed transition.

```go
limit, err := middleware.Limit(32)
if err != nil { return err }
cfg := stepharbor.Config{
    Storage: sqlite.Storage("app.db"),
    RecordCodec: record.RecordOptions{},
    Middleware: []worker.Middleware{
        middleware.Observe(func(o middleware.Observation) {
            log.Printf("%s attempt=%d duration=%s err=%v",
                o.Kind, o.Attempt, o.Duration, o.Err)
        }),
        limit,
    },
}
```

A shared Limit instance bounds concurrent handlers. Excess admission returns ErrBusy for durable retry instead of blocking; exhaustion can fail the job. It is not HTTP admission control or a persistent capacity budget. Observe callbacks must be concurrency-safe and fast. Authorize checks each attempt; denial is permanent, but does not replace authentication at the business boundary. Custom middleware should invoke next, preserve job identity, errors and transitions, and never independently replay external effects.

For production metrics, tracing boundaries and profiling, see the [observability adapter guide](../plugins/observability/README.md). Handler attempts and persistence timing are not durable terminal results.

## 2. Per-plan execution policy

```go
cfg.ConfigureWorker = func(info stepharbor.WorkerInfo, w *worker.Config) error {
    if info.Role == stepharbor.ChildWorker {
        w.Concurrency = 8
        w.Timeout = 20 * time.Second
        w.Lease = 30 * time.Second
    }
    w.Recovery = recovery.Policy{
        MaxAttempts: 3,
        BaseDelay: time.Second,
        MaxDelay: 10 * time.Second,
    }
    return nil
}
```

Roles are StandaloneWorker, CoordinatorWorker and ChildWorker. Do not replace Store, Handler, LocalHandler, Kind, Version or shared Resources. Concurrency is per plan, not a global application limit. The scheduler shares CPU, network, database and live-job permits; resource scopes determine when CPU is released during I/O. External calls must respect context cancellation. recovery.Permanent(err) preserves the cause and disables automatic retries. External effects need independent idempotency.

## 3. Component lifecycle

Register components implementing Start(context.Context) error and Close() through App.Use with WithComponent(lifecycle.Manage(...)):

```go
if err := app.Use("transform", stepharbor.WithComponent(lifecycle.Manage(op))); err != nil {
    return err
}
// Bind all plans, then call app.Start(ctx).
```

Use App.Use for a lifecycle.Component returning a Runner, cleanup function and error. Components open in declaration order, run concurrently, cancel siblings on errors and close in reverse order after joining. Startup rollback cancels context before closing opened components. Never synchronously close the owning App from a component callback. The creator owns resources constructed but not successfully registered or started.

## 4. Custom storage

CustomStorage accepts func(context.Context) (stepharbor.StorageAdapter, error). The adapter supplies Base (DurableStore), Child (queue.Store), Join (orchestration.SpawnBackend), Tree (orchestration.TreeLifecycle) and optional Close.

| Interface | Required semantics |
|---|---|
| Base | Transactions, fencing, callbacks, results, status, recovery and cancellation |
| Child | Atomic child terminal transition and join receipt |
| Join | Consistent membership, results and early decisions |
| Tree | Durable cascade intent, fencing and interrupted cancellation recovery |
| Close | Release only application-owned resources |

All four interfaces must share a consistency and transaction domain. An opener that fails must clean up its own resources; after successful return App owns Close. Interface conformance is not proof of consistency. Third-party adapters need independent concurrency, fault injection and recovery tests. See the SQLite custom adapter test in extension_contract_test.go and [persistence internals](PERSISTENCE.md).

## 5. Validate extensions

```sh
go test -count=1 .
go test -race ./src/middleware ./src/lifecycle ./src/scheduler ./src/recovery
go test -race ./...
```

Check success and error propagation, permanent errors, duplicate callbacks, resource release, startup rollback, expired leases and storage atomicity. See [scenario validation](../examples/SCENARIOS.md) for the full backend matrix. Passing tests does not guarantee exactly-once external execution.

## 6. Optional execution policy plugins

`workflow.Spec.InlinePolicy` accepts a pure build-time callback over a copied execution plan. It may only lower the configured inline limit or request checkpoints on declared edges; Core rejects invalid proposals before creating the plan. No plugin can grant new replay permissions or alter handlers. The default is unchanged. Use `plugins/optimizer.Linear` for a conservative policy that preserves branch and join boundaries, optionally limiting claim length. This can increase persistence and change retry granularity; opt in only if those differences are acceptable, and use a new workflow version for deployed plans when changing checkpoint policy. Middleware still wraps runtime handler calls rather than compiling plans. Policy errors fail Build; no silent fallback.

## 7. Optional resource and worker policy plugins

`plugins/admission` composes existing scheduler lanes and operation.NetworkPolicy, with caller-classified overload cooldown. Share one controller across operations; callers still own error classification and retry policy. It is process-local, not a distributed limiter. `plugins/tuning.ByRole` selects existing worker performance profiles through Config.ConfigureWorker; Auto retains the existing adaptive persistence controller. Neither plugin creates a worker, replaces storage, or retries calls. See the plugin READMEs for configuration and limitations.

## Optional cache policies

Choose a cache by business intent (ordinary values, query loading, batch tiers, one live resource, or versioned vectors) using the [Cache guide](../plugins/cache/README.md). Start with its recommended existing entry point; no knowledge of internal cache scheduling is required for the common path.

## Optional search policies

`plugins/search` supplies typed adaptive beam selection and fair round-robin candidate allocation. It builds on `src/rank`; the application retains scoring, deduplication, domain validity and durable orchestration. See [search policies](../plugins/search/README.md).

`plugins/lean` provides an optional local, versioned Lean diagnostic session. The application owns source trust and proof certification. See [Lean adapter](../plugins/lean/README.md).

`plugins/llm/ollama.GenerateJSON[T]` adapts local model generation to strictly decoded typed JSON using `src/httpkit`. Prompts, model options and domain validation remain in the application. See [Ollama adapter](../plugins/llm/ollama/README.md).

`plugins/lean.Project.Check` also exposes standalone trusted-source verification with bounded process output; application-specific theorem and axiom checks stay outside the plugin.

`plugins/knowledge` provides a scoped typed SQLite catalog, bounded priority lookup. Domain validation and relevance remain caller-owned. See [knowledge catalog](../plugins/knowledge/README.md).

`plugins/search.NewHistory` supplies reusable typed history observations (visits, predecessor, repeated fingerprint, stagnation, ancestor recurrence) without owning persistence or interpreting domain equivalence.

`plugins/search.AppendOnce` and `AwaitTerminal` consolidate node-owned DAG expansion reconciliation and terminal observation, using the existing graph handle. Stable checkpointed IDs are required; external producers must not use automatic sealing.

`plugins/search.RunGraph` and `RunExpandingGraph` consolidate single-run DAG application assembly and resume for sealed and node-owned expanding graphs, reusing `stepharbor.Open`, `BindDAG` and the existing graph handle.

### Low-level batching and protocol boundaries

Use `batch.OpenProcessor` for a managed typed request/reply queue; pass `batch.DefaultProcessorConfig()` for default limits or an explicit `ProcessorConfig` to retain zero capacity (unbuffered) or zero wait (immediate drain). Close the processor and wait for `Done()` when the owner shuts down. `Submit`, `TrySubmit` and `SubmitWhile` distinguish blocking admission, immediate overload rejection and resource-aware waiting. `Run`/`RunGrouped` are for caller-owned channels; `Sink` is for replayable, non-acknowledged effects. Durable writes remain in the queue/worker contract. For direct protocol clients use `src/service/wire.NewClient`; generic similarity functions live in `src/similarity`, and graph identity/validation helpers in `src/dag/model`.
