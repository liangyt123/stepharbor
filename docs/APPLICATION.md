# Application API

[简体中文](APPLICATION.zh-CN.md) · [Home](../README.md)

The root package `stepharbor` provides application assembly, not a second execution engine. It constructs ordinary workflow workers sharing the existing Engine resource coordinator.

For a new independent Go project, start with the [consumer guide](CONSUMER.md). API fragments use `preset` (`github.com/liangyt123/stepharbor/plugins/storage/preset`) and, for workflow codecs, `recordcodec` (`github.com/liangyt123/stepharbor/plugins/codec/record`).

## Execution modes

Choose how to execute the same typed plan, rather than defining a second workflow.

| Mode | Entry | Semantics |
|---|---|---|
| Direct | `plan.Run(ctx, input, workflow.WithMaxSteps(1024))` | Synchronous typed steps and declared branches, no queue, serialization or store. |
| Memory | `preset.Memory()` | Process-local queued orchestration: Task, Workflow, DAG, Search, Tree, FanOut, retries and callbacks. |
| Durable | `preset.SQLite(path)`, `preset.SQL(...)`, `preset.Redis(...)` | Queued orchestration with persistent checkpoints and recovery when storage is configured durably. |

```go
// Direct: no application or storage setup.
result, err := plan.Run(ctx, input)

// Memory: keep the same Bind / Start / Submit / Await / Close lifecycle.
app, err := stepharbor.Open(ctx, preset.Memory(preset.WithWorkers(4)))
```

Direct execution runs in the caller's goroutine, with a default limit of 1024 handler invocations. It reuses declared edge validation. Async steps are rejected before any handler runs; waits, spawn and transactional effects returned by a handler fail explicitly. The caller owns concurrency, retry policy, cancellation and external effects; existing Operation and scheduler policies can be composed explicitly. No automatic Worker middleware or recovery is provided in Direct mode.

Memory uses an owned, private native transactional store per Open. It needs no database service or persistent application-state file and does not execute SQL. Data and callbacks are lost on Close or process exit; there is no cross-process recovery. Bound workload and retained results to control memory usage. Use Durable for restart recovery or persistent SQL business transactions. External effects are not rolled back by closing a Memory application.

## Lifecycle

1. `Open(ctx, preset.SQLite(path, preset.WithWorkers(4)))` initializes storage. Its context bounds setup.
2. Bind all plans with `BindTask`, `Bind`, `BindSearch`, `BindTree`, `BindDAG` or `FanOut` before starting.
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
| BindTree | Root and recursive child plans built against the application join backend | Root plan result |
| BindDAG | Typed nodes, dependencies and child plan | GraphHandle, dag.Result (node states and successful values) |
| FanOut | One-round split, child plan and collector | FanOutResult, including completion, timeout and issued count |

Handle.Submit commits the initial checkpoint; Await reads persisted results; Run combines them. Submit and Await are separate operations. Duplicate IDs are rejected by the store; after an ambiguous submission, reconcile or await the existing ID rather than changing it. The stable physical ID from Handle.JobID is scoped to the workflow name, version and logical ID. Keep versions stable for compatible persisted checkpoints. New application IDs do not address legacy jobs enqueued with raw IDs.

Status returns durable metadata: state, last error, attempts and replay count. Await and Plan.AwaitResult share terminal-state handling. SQL and Redis return queue.ErrJobNotFound, queue.ErrJobFailed, queue.ErrJobCancelled or queue.ErrResultUnavailable directly; only active jobs continue waiting. The successful result path does not perform an additional status read. Third-party result-only readers have no terminal inspection capability.

Retry is restricted to single-step BindTask handles and uses existing failed-job replay. It requires a failed terminal state and preserves input and logical identity. Complex workflows and Search return ErrReplayUnsupported to protect immutable child receipts and recovery semantics. Serialize operator replay requests; reconcile ambiguous responses with Status. Cancelling a wait does not cancel the persisted job; group cancellation remains available through orchestration. Handlers must tolerate replay; external effects must be idempotent.

## Batch submission, callbacks and cancellation

```go
err := handle.SubmitBatch(ctx, []stepharbor.Submission[Order]{
    {ID: "order-001", Input: first},
    {ID: "order-002", Input: second},
})
```

Each batch accepts 1 to 128 items. Validate IDs and encode inputs before committing a single transaction; duplicate IDs or storage errors reject the whole batch. SQL uses multi-row inserts, Redis uses existing transaction staging and atomic commit. The bound limits item count, not the byte size of an arbitrary individual input.

`handle.Signal(ctx, logicalID, callbackKey, payload)` delivers to the existing durable inbox. Use the key issued by the workflow. Repeated identical deliveries, conflicts and expiry follow the adapter contract. External callers cannot send internal join: notifications. Authentication and provider identity verification remain the application's responsibility.

`Handle.Cancel(ctx, logicalID, reason)` fences standalone tasks and cascades cancellation through retained descendant groups for complex workflows. The durable cancellation intent is resumed by the application's recovery service after interruption. Repeated cancellation preserves the original reason. Completed roots cannot be cancelled; failed complex roots retain their failure while descendants are cancelled. Cancellation cannot undo external effects or guarantee immediate interruption of a running function. Cancelled tasks cannot be replayed; use a new logical ID for a new execution.

## Recursive workflows

`BindTree(app, plans)` accepts a function that builds the root and recursive child plans using the application's JoinReader. The two plan names must be distinct. The child worker uses join-aware storage and may spawn its own plan. Search and Tree share registration logic. Domain code owns depth, budgets, termination and idempotency.

See [deep research](../examples/deep-research/README.md).

## Linear workflows

For a fixed sequence of state transformations, build an ordinary Plan without manually declaring graph edges:

```go
plan, err := workflow.Flow(recordcodec.RecordOptions{}, "order", "1", func(s Order) Order { return s },
    workflow.Transform("validate", validate),
    workflow.Transform("prepare", prepare),
)
handle, err := stepharbor.Bind(app, plan)
```

Both validate and prepare have signature `func(context.Context, Order) (Order, error)`. Start the app after binding, then submit through the handle. `Flow` advances to the next declaration by default. `Transform` handles state changes, `Do` handles explicit outcomes and transactional effects, and `Await` handles callbacks. Each stage keeps its durable boundary unless explicitly declared with replay-safe `Compute`. Handlers must tolerate replay.

Use `To("approve", "reject")` to declare a stage's allowed successors. A `Do` handler or an `Await` callback selects a successor with `workflow.GoTo`. Use `To()` to declare a stage with no successors even when more stages follow in the declaration. `workflow.Complete` finishes the workflow at the current stage. See the [branching quickstart](../examples/quickstart/main.go).

After authenticating an HTTP or CLI callback, pass the logical job ID, issued key, and event body to `handle.Signal`. The same stage resumes from its durable wait. The [restart test](../restart_contract_test.go) exercises this path with an approval and a rejection.

Run the [complete example](../examples/quickstart/pipeline/main.go):

```sh
go run ./examples/quickstart/pipeline
```

## Storage and limits

For dependency isolation, choose `memory.Storage()`, `sqlite.Storage(path)`, `sqljoin.Storage(gormqueue.Store, prefix)` (plugins/storage/orchestration), or `redisqueue.Storage(redisqueue.Store)` (plugins/storage/redis) directly in `stepharbor.Config`, with `record.RecordOptions{}`. The combined presets below import all backend factories. See [Storage adapters](../plugins/storage/README.md).

- preset.Memory(): owned native process-local transactional store; state is not retained across Open or process exit.
- preset.SQLite(path): owned local file connection; requires CGO and a C compiler.
- preset.SQL(gormqueue.Store, prefix): borrowed GORM connection, with a stable dedicated join prefix. Supports SQLite, PostgreSQL and MySQL.
- preset.Redis(redisqueue.Store): borrowed standalone Redis client with a stable prefix. Configure persistence and noeviction.

SQL initializes ordinary queue and join tables together. Borrowed connections remain open after App.Close. Config.Performance uses the existing Worker Auto, Latency and Throughput profiles; Auto is the default. Use ConfigureWorker for per-plan execution policy; native transactions and adapter-specific integrations can still use Engine and the adapter APIs.

Workers defaults to four per normal or child plan, plus one coordinator per search or tree. It is not a global worker limit; Resources configures shared resource permits. BindSearch constructs and registers its own join-aware child worker; avoid sharing that child registration with unrelated plans in this version. Search limits and termination checks still belong to the domain strategy.

## Examples

- [Group chat](../examples/group-chat/README.md): bounded fan-out, batched SQL effects and shared history.

- [Payment workflow](../examples/payment/README.md): durable callbacks, SQL receipt commits and reconciliation.

- [Automated testing](../examples/automated-testing/README.md): application-bound matrix pipeline.
- [Market intelligence](../examples/market-intelligence/README.md): application-bound iterative search.

- [Multi-agent collaboration](../examples/multi-agent/README.md): shared review strategy executed through RunSearch.
- [Auto optimizer](../examples/auto-optimizer/README.md): application-level search with explicit worker profiles inside measurement trials.
- [Scientific discovery](../examples/scientific-discovery/README.md): borrowed SQL connection with domain budgets and a separate execution ledger.

- [Deep research](../examples/deep-research/README.md): HTTP DAG execution; recursive RunTree remains a regression scenario.
- [Model training](../examples/model-training/README.md): batch submission, Signal and explicit resource admission.
- [Streaming ETL](../examples/streaming-etl/README.md): bounded atomic submission windows and batched Operations.

Independent measurement trials, native transactions and advanced control can still use lower-level APIs.

Use the root application API for ordinary business code; lower-level interfaces are for custom adapters, native transactions and controlled performance experiments.

## Scoped tasks and one-round fan-out

Standalone programs can execute one durable function with `RunTask(ctx, cfg, name, version, id, input, fn)`, closing the application on exit. Long-running services should explicitly Open, Bind, Start and Close; do not open one app per request. WithApp owns scoped cleanup and preserves close errors; its body still binds before starting.

`FanOut(app, name, version, maxItems, timeout, split, child, collect)` expresses a bounded parallel round. Split produces child inputs; collect receives successful results in original order. Empty or oversized splits and failed or cancelled children prevent collection. It reuses Search's durable spawn/join mechanism and completes directly on success without another round checkpoint. FanOutResult.TimedOut reports timeout and does not imply external effects stopped. See [group chat](../examples/group-chat/README.md).

On Memory, PostgreSQL and Redis, FanOut and each `BindSearch` round can use one batch lease when the
child is a single replay-safe synchronous step such as `workflow.Compute`,
and inline execution is enabled. Per-child execution hooks and plans with
independent durable steps use individual child leases. The parent always
reads join receipts in input order. Memory uses a batch lease for groups with
multiple members and keeps their checkpoints in the process-local Store. For
individual child leases, overlapping Memory writes can share a transaction in
Auto mode and dispatch as soon as the queue is drained.

### Scoped execution entry points

| Function | Scope |
|---|---|
| RunTask(ctx, cfg, name, version, id, input, fn) | One durable function |
| RunFlow(ctx, cfg, plan, id, input) | One validated Plan |
| RunSearch(ctx, cfg, name, version, limits, strategy, child, id, input) | Bounded iterative search |
| RunTree(ctx, cfg, build, id, input) | Recursive task tree |

All four entry points share scoped lifecycle ownership and combine close errors with execution errors. Durable identities derive from plan name, version and logical ID; duplicate IDs are not automatically rerun. Reuse handles in long-running services.

## Extension contracts

Global Config.Middleware wraps per-plan middleware configured through ConfigureWorker. WorkerInfo identifies the plan and role. Middleware must preserve job identity and durable boundaries; it must not replay external side effects independently. Observations describe attempts rather than committed transactions. Limit rejects excess work with a transient error that can exhaust the retry budget.

App.Use with WithComponent or WithDrain register lifecycle components before Start. Components must honor cancellation; opened components close in reverse order on startup failure. Do not synchronously close the owning App from a component callback.

CustomStorage accepts an initialized StorageAdapter. Base, Child, Join and Tree must share one transaction domain and preserve fencing, atomic spawning, event and receipt consistency. Optional Close transfers resource ownership to App. Interface conformance alone is not durability certification; third-party implementations require their own failure-recovery and transactional tests.

recovery.Permanent(err) preserves the cause and prevents automatic retry. CPU, network, database and live-job permits remain under the shared scheduler.

Ordinary PRs run fast CI; add the full-ci label or dispatch CI for complete validation. Dispatch Performance separately. Before release, verify full tests, race checks, performance results and documentation against the same revision.

See the [extension guide](EXTENSIONS.md) for code fragments and validation contracts.

## Dynamic dependency graphs

Open an application, register the plan before Start, and close it after use. The fragment assumes an initialized app and bounded ctx; import context, stepharbor, github.com/liangyt123/stepharbor/src/dag and github.com/liangyt123/stepharbor/src/workflow.

```go
type Task = dag.Task[int, int]
child, err := workflow.Flow(recordcodec.RecordOptions{}, "node", "1", func(t Task) int { return t.Input },
    workflow.Transform("sum", func(_ context.Context, t Task) (Task, error) {
        for _, p := range t.Parents {
            t.Input += p.Value
        }
        return t, nil
    }))
// Check err before binding.
h, err := stepharbor.BindDAG(app, "diamond", "1",
    dag.Limits{MaxNodes: 100, MaxParallel: 4}, child)
// Check err; start app before submitting.
result, err := h.Run(ctx, "graph-001", []dag.Node[int]{
    {ID: "a", Input: 1},
    {ID: "b", Input: 2, DependsOn: []string{"a"}},
    {ID: "c", Input: 3, DependsOn: []string{"a"}},
    {ID: "d", Input: 4, DependsOn: []string{"b", "c"}},
})
// Check err and node statuses; result.Values["d"] == 11 on success.
```

Submit / Run create sealed graphs; Create / Append / Seal permit bounded append-only expansion. Snapshot reads graph metadata; Await observes persisted results, not scheduling. Done means every node is terminal, not all succeeded. Cancel fences admitted jobs and cancels pending nodes. A timed-out Await does not cancel work. Reattach using the same binding name, version and logical ID.

Memory, PostgreSQL and Redis use one graph lease for sealed graphs submitted with a
single replay-safe synchronous step and inline execution enabled. The Worker
reuses parent results within the graph and saves progress in bounded
checkpoints. Appendable graphs and plans with per-node hooks or independent
durable steps use node leases.

GraphHandle.Submit(ctx, id, nodes, gormqueue.Write(write)) atomically commits SQL domain records and a sealed graph. Redis rejects this SQL-only operation before the callback. Here `gormqueue` is the alias for `github.com/liangyt123/stepharbor/plugins/storage/gorm`, and `write` is a `func(*gorm.DB) error`. See [DAG limits](../src/dag/README.md).
