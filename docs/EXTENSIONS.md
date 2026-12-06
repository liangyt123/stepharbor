# Extension guide

[简体中文](EXTENSIONS.zh-CN.md) · [Application API](APPLICATION.md) · [Architecture](../ARCHITECTURE.md)

Use Task, Flow, Search, Tree or FanOut for domain code. Extend execution policy through the application facade rather than constructing a second engine. Go fragments omit imports and some application definitions; see extension_contract_test.go and src/middleware for executable contracts.

## 1. Middleware

Global Config.Middleware wraps plan-specific middleware in declaration order. Each handler invocation can be retried; an observed success is not a committed transition.

```go
limit, err := middleware.Limit(32)
if err != nil { return err }
cfg := stepharbor.Config{
    Storage: stepharbor.SQLite("app.db"),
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

Register components implementing Start(context.Context) error and Close() through App.Manage:

```go
if err := app.Manage("transform", op); err != nil {
    return err
}
// Bind all plans, then call app.Start(ctx).
```

Use App.Use for a lifecycle.Component returning a Runner, cleanup function and error. Components open in declaration order, run concurrently, cancel siblings on errors and close in reverse order after joining. Startup rollback cancels context before closing opened components. Never synchronously close the owning App from a component callback. The creator owns resources constructed but not successfully registered or started.

## 4. Custom storage

CustomStorage accepts func(context.Context) (stepharbor.StorageAdapter, error). The adapter supplies Base (DurableStore), Child (queue.Store), Join (orchestration.JoinReader), Tree (orchestration.TreeLifecycle) and optional Close.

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
