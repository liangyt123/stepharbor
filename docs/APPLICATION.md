# Application API

[简体中文](APPLICATION.zh-CN.md) · [Home](../README.md)

The root package `stepharbor` provides application assembly, not a second execution engine. It constructs ordinary workflow workers sharing the existing Engine resource coordinator.

## Lifecycle

1. `Open(ctx, Config{Storage: SQLite(path), Workers: 4})` initializes storage. Its context bounds setup.
2. Bind all plans with `BindTask`, `Bind` or `BindSearch` before starting.
3. `Start(lifetimeCtx)` starts registered workers. This context governs the application lifetime, not just startup.
4. Submit work and await persisted results using typed handles.
5. `Close()` stops workers and active handle calls before closing owned storage. Call even if startup fails; do not call it from a worker handler or its error callback.

Run the [minimal program](../examples/quickstart/task/main.go):

```sh
go run ./examples/quickstart/task
```

## Typed handles

| Function | Input | Result |
|---|---|---|
| BindTask | Typed function | Function result |
| Bind | Existing Workflow plan state | Plan result |
| BindSearch | Domain search state, strategy and child plan | Complete search.State, including status |

Handle.Submit commits the initial checkpoint; Await reads persisted results; Run combines them. Submit and Await are separate operations. Duplicate IDs are rejected by the store; after an ambiguous submission, reconcile or await the existing ID rather than changing it. The stable physical ID from Handle.JobID is scoped to the workflow name, version and logical ID. Keep versions stable for compatible persisted checkpoints. New application IDs do not address legacy jobs enqueued with raw IDs.

Status returns durable metadata: state, last error, attempts and replay count. Await and Plan.AwaitResult share terminal-state handling. SQL and Redis return queue.ErrJobNotFound, queue.ErrJobFailed, queue.ErrJobCancelled or queue.ErrResultUnavailable directly; only active jobs continue waiting. The successful result path does not perform an additional status read. Third-party result-only readers have no terminal inspection capability.

Retry is restricted to single-step BindTask handles and uses existing failed-job replay. It requires a failed terminal state and preserves input and logical identity. Complex workflows and Search return ErrReplayUnsupported to protect immutable child receipts and recovery semantics. Serialize operator replay requests; reconcile ambiguous responses with Status. Cancelling a wait does not cancel the persisted job; group cancellation remains available through orchestration. Handlers must tolerate replay; external effects must be idempotent.

## Linear workflows

For a fixed sequence of state transformations, build an ordinary Plan without manually declaring graph edges:

```go
plan, err := workflow.Linear("order", "1", func(s Order) Order { return s },
    workflow.LinearStep[Order]{Name: "validate", Run: validate},
    workflow.LinearStep[Order]{Name: "prepare", Run: prepare},
)
handle, err := stepharbor.Bind(app, plan)
```

Both validate and prepare have signature `func(context.Context, Order) (Order, error)`. Error checks are omitted in this fragment; start the app after binding, then submit through the handle. Linear converts ordered steps into the existing Spec without inferring replay-safe inlining. Use Spec for branching, callbacks and transactional effects. Handlers must tolerate replay.

Run the [complete example](../examples/quickstart/pipeline/main.go):

```sh
go run ./examples/quickstart/pipeline
```

## Storage and limits

- SQLite(path): owned local file connection; requires CGO and a C compiler.
- SQL(gormqueue.Store, prefix): borrowed GORM connection, with a stable dedicated join prefix. Supports SQLite, PostgreSQL and MySQL.
- Redis(redisqueue.Store): borrowed standalone Redis client with a stable prefix. Configure persistence and noeviction.

SQL initializes ordinary queue and join tables together. Borrowed connections remain open after App.Close. The facade does not configure outbox notifications or custom worker profiles; use the existing Engine and adapter APIs for advanced settings.

Workers defaults to four per normal or child plan, plus one coordinator per search. It is not a global worker limit; Resources configures shared resource permits. BindSearch constructs and registers its own join-aware child worker; avoid sharing that child registration with unrelated plans in this version. Search limits and termination checks still belong to the domain strategy.

## Examples

- [Automated testing](../examples/automated-testing/README.md): application-bound matrix pipeline.
- [Market intelligence](../examples/market-intelligence/README.md): application-bound iterative search.

- [Multi-agent collaboration](../examples/multi-agent/README.md): shared review strategy bound through BindSearch.
- [Auto optimizer](../examples/auto-optimizer/README.md): application-level search with explicit worker profiles inside measurement trials.
- [Scientific discovery](../examples/scientific-discovery/README.md): borrowed SQL connection with domain budgets and a separate execution ledger.

Advanced examples can still use the lower-level APIs for recursive spawn, explicit resource admission, external callbacks and batching.

All existing low-level interfaces remain available.
