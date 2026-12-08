# User guide

[简体中文](GUIDE.zh-CN.md)

[Home](README.md) · [Architecture](ARCHITECTURE.md) · [Examples](examples/README.md)

StepHarbor validates typed workflow graphs and owns persistence, concurrency, retries, leases and asynchronous waits. Applications provide their data sources and domain policies. See [persistence internals](docs/PERSISTENCE.md) for low-level scheduling and storage contracts.

For a new independent Go project, start with the [consumer guide](docs/CONSUMER.md). API fragments use `preset` (`github.com/liangyt123/stepharbor/plugins/storage/preset`) and, for workflow codecs, `recordcodec` (`github.com/liangyt123/stepharbor/plugins/codec/record`).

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

## 0. Choose the business expression first

Run `go run ./examples/quickstart/task` from the module root. Go 1.25+ is required; SQLite examples require CGO and a C compiler.

```go
result, err := stepharbor.RunTask(ctx, preset.SQLite("app.db"), "double", "1", "job-001", 21,
    func(ctx context.Context, n int) (int, error) {
        return n * 2, nil
    })
```

Supply a bounded context and handle err. This fragment belongs inside a function with context, stepharbor and preset imported. The result is 42; a duplicate logical ID in the same storage does not automatically rerun.

| Pattern | Recommended entry point | Example |
|---|---|---|
| One task | RunTask | [Task](examples/quickstart/task/main.go) |
| Ordered flow | Flow + RunFlow | [Pipeline](examples/quickstart/pipeline/main.go) |
| Iterative computation | RunSearch | [Auto optimizer](examples/auto-optimizer/README.md) |
| Recursive tree | RunTree | [Recursive research scenarios](examples/deep-research/README.md) |
| Dynamic dependencies, multiple parents | BindDAG | [Deep research DAG](examples/deep-research/README.md) |
| One parallel round | FanOut + Handle | [Group chat](examples/group-chat/README.md) |
| Long-running service, multiple plans | Open / Bind / Start / Close | [Payment](examples/payment/README.md) |
| Stateless computation | plugins/matching, plugins/retrieval, src/rank, src/similarity | [Voice matching](examples/voice-matching/README.md) |

Start with the [Application API](docs/APPLICATION.md). Ordinary ordered flows need no manually declared Steps map:

```go
plan, err := workflow.Flow(recordcodec.RecordOptions{}, "greeting", "1", func(s string) string { return s },
    workflow.Transform("normalize", func(_ context.Context, s string) (string, error) {
        return strings.TrimSpace(s), nil
    }),
    workflow.Transform("greet", func(_ context.Context, s string) (string, error) {
        return "Hello, " + s + "!", nil
    }),
)
// After checking err, call stepharbor.RunFlow(ctx, cfg, plan, id, input).
```

Transform handles ordinary state changes, Do returns explicit outcomes, and Await declares callbacks. Flow retains durable stage boundaries without automatically enabling ReplaySafe. Use Spec below for arbitrary branches, cycles and engine metadata. The linked examples contain complete programs. The advanced sections below cover native transactions, custom workers and component composition; they are not mandatory for ordinary applications.

## 1. Define a typed workflow

State must round-trip through its codec. By default, records use MessagePack and try fast Zstd compression at 1 KiB, retaining it only when at least 12.5% is saved. Declare steps, allowed edges and final results in a single workflow.Spec.

```go
type State struct {
	UserID     string
	Candidates []Person
	Top        []retrieval.Scored[Person]
}

type Result struct { People []Person }

plan, err := workflow.Build(workflow.Spec[State, Result]{
    Codec: recordcodec.RecordOptions{},
	Name: "people", Version: "v1", Start: "recall",
	Steps: map[string]workflow.Step[State]{
		"recall": {Next: []string{"rank"}, Run: recallPeople},
		"rank":   {Next: []string{"finish"}, Run: rankPeople},
		"finish": {Run: finish},
	},
	Result: func(s State) Result {
		people := make([]Person, len(s.Top))
		for i := range s.Top { people[i] = s.Top[i].Value }
		return Result{People: people}
	},
})
```

Use workflow.Continue for a single declared edge, GoTo for an explicit branch, and Complete for a terminal result. Build rejects invalid names, edges, start steps and unreachable steps. Plan.Mermaid renders the validated graph. Adapt typed operations with workflow.OperationStep and register their lifecycle. Inject Spec.Propagator to persist trace carriers and restore them when workers claim jobs; operations and workers accept provider-neutral tracers.

## 2. Retrieve and rank candidates

retrieval.Strategy combines sharded pagination, eligibility, scoring and Top-K. Defaults are page size 100 and scan concurrency 4. Scans retain bounded pages and Top-K results, not the full catalog.

```go
strategy, err := retrieval.NewStrategy[Query, Person](peopleSource,
	retrieval.ScanConfig[Query, Person]{
		PageSize: 100,
		Eligible: eligible,
		Score:    score,
		Better: func(a, b retrieval.Scored[Person]) bool {
			if a.Score == b.Score { return a.Value.ID < b.Value.ID }
			return a.Score > b.Score
		},
	},
)
if err != nil { return err }

top, err := strategy.TopK(ctx, query, 20)
```

retrieval.TopKStep adapts a strategy to a typed workflow step using a state-to-query projection and a result mapping. Implement retrieval.ShardedSource with stable cursors and domain-defined filters/scores. Total scan cost still depends on catalog size and shard count. matching composes retrieval and reranking; `src/rank` provides reusable Top-K and `src/similarity` provides mathematical scoring primitives.

## 3. Advanced: native transactions and durable workers

The opaque queue.Transaction may be a native GORM transaction. Every state update, retry and failure must check its current fence.

```go
store := gormqueue.Store{DB: db, EnableOutbox: true, Tables: queue.TableNames{
	Jobs: "people_jobs", Events: "people_events", Results: "people_results",
}}
if err := store.EnsureTables(ctx); err != nil { return err }

notifier := redisqueue.Notifier{Client: redisClient, Prefix: "people", ConsumerID: workerInstanceID}
worker, err := plan.NewWorker(store, store, worker.Config{
	Concurrency: 12,
	Lease:       30 * time.Second,
	Timeout:     20 * time.Second,
	Notifier:    notifier,
		Outbox:      &queue.OutboxConfig{},
})
if err != nil { return err }

err = store.Transact(ctx, func(tx queue.Transaction) error {
	// Application records can be written with tx.(*gorm.DB).
	return plan.Enqueue(ctx, store, tx, jobID, userID, State{UserID: userID}, time.Now())
})
if err != nil { return err }

go worker.Run(serviceContext)
```

Enqueue the application request and workflow in the same SQL transaction. A plan's worker handles its declared steps and atomically persists transitions. Cancel the service context to stop taking work; unfinished leases remain recoverable.

For SQL polling without Redis, omit EnableOutbox, Outbox and Notifier. SQL outbox rows commit with transitions; Redis Streams only deliver wake-up hints. Use unique stable ConsumerIDs. Workers always claim from the authoritative store; notifications may duplicate or be lost. Polling provides recovery.

Use recovery.Manager to list and explicitly replay failed jobs. Replay resets attempt, advances replay count and fence, and commits any outbox wake-up. recovery.HTTPHandler supports an application-provided authorization policy.

```go
recoveryAdmin := recovery.Manager{Store: store, Kind: "people.*", Version: "v1"}
failed, err := recoveryAdmin.Failed(ctx, "", 100)
if err != nil { return err }
if len(failed) > 0 {
    if err := recoveryAdmin.Replay(ctx, failed[0].ID); err != nil { return err }
}
```

### Worker performance profiles

```go
w, err := plan.NewWorker(store, events, worker.Config{
    Concurrency: 8,
    Performance: worker.Auto, // optional
})
```

| Profile | Behavior |
|---|---|
| Auto (default) | Eligible workers begin direct and conservatively probe batching under sustained competing persistence demand. |
| Latency | Direct persistence, avoiding coalescing delay. |
| Throughput | Bounded batches where supported; direct fallback otherwise. |

Profiles do not change fencing, retries, leases or ordinary effect atomicity. Explicit BatchEffect/GroupedEffect may share rollback; Auto does not automatically opt ordinary effects into a shared transaction. Advanced tuning includes ClaimBatch, ApplyBatch, ApplyDelay, AdaptiveApply, AdaptiveAdvance, PersistenceShards, DisableBatchAdvance, DisableBatchEffects, PollMin and MaxLocalSteps. Explicit overrides keep their intent; Performance is the sole profile entry point. Incompatible options are rejected.

### Standalone Redis

Pass redisqueue.Store{Client: client, Prefix: "people"} as both queue and events store. It persists checkpoints, callbacks, results, leases and failed jobs. Transact stages Enqueue/EmitEvent writes and commits them atomically. Structured Spawn is supported; arbitrary transaction Effects require SQL. Use a dedicated persistent standalone Redis with AOF, durable storage and noeviction. Retention is explicit. Redis Notifier can independently wake SQL workers. See [durable review](examples/durable-review/README.md).

## 4. Cache

Cache is an optional plugin at [`plugins/cache`](plugins/cache/README.md). Use `github.com/liangyt123/stepharbor/plugins/cache/vectors` for versioned vectors and register its loader with `App.Use with WithComponent(lifecycle.Manage(...))` or `engine.WithManaged`.

cache provides typed stale-while-revalidate, request coalescing, batch loading and read-through. The authoritative loader remains explicit. Inject cache.BatchLoader.GetMany; use Ristretto or Redis adapters, or an in-memory fixture.

```go
reader, err := cache.NewScopedReader[int, string, Person](cache.BatchPolicy[cache.ScopedKey[int, string], Person]{
    Tiers: []cache.BatchTier[cache.ScopedKey[int, string], Person]{localRistretto.Tier(), rediscache.TierWithKey(redisLoader, encodeScopedKey)},
    Load: loadPeopleFromDB,
})
```

Reads traverse L1, Redis and the data source, backfilling earlier tiers. Each tier exposes Lookup/Fill. Use ScopedLoader for SWR/coalescing, and run its refresh loop under the service lifecycle. Ristretto uses a bounded shadow across asynchronous admission and tombstones for deletion. Redis invalidation streams broadcast using a distinct node ID and consumer group; use TTL as a final bound on missed events. Cache is not authoritative state.

```go
loader := ristrettostore.NewScopedLoader(30*time.Second, loadPeople,
    ristrettostore.Config[ristrettostore.ScopedKey[string, string], Person]{
        Key: encodePersonKey, Cost: func(Person) int64 { return 1 },
        HardTTL: 5*time.Minute, MaxCost: 100_000,
        NumCounters: 1_000_000, BufferItems: 64,
    },
)
if err != nil { return err }
go loader.Run(serviceContext)
defer loader.Close()
```

## 5. External callbacks

Async steps submit external work, persist a wait and resume on an event or timeout. Authenticate the callback before calling queue.Events.EmitEvent in a transaction. Identical duplicate events are idempotent; conflicting or expired events are rejected.

```go
{
	Name: "review", Next: []string{"rank"},
	Async: &workflow.Async[State]{
		Start: func(ctx context.Context, step workflow.StepContext, state State, key string) error {
			// Use key as the external request's idempotency key.
			return submitReview(ctx, state, key)
		},
		OnEvent: func(ctx context.Context, step workflow.StepContext, state State, event []byte) (workflow.Outcome[State], error) {
			return workflow.GoTo(applyReview(state, event), "rank"), nil
		},
		OnTimeout: func(ctx context.Context, step workflow.StepContext, state State) (workflow.Outcome[State], error) {
			return workflow.Complete(markReviewExpired(state)), nil
		},
		Timeout: 5 * time.Minute,
	},
}
```

Use the key supplied to Start as the provider idempotency key and callback key. The default workflow.CallbackKey includes job ID, step, generation and replay count. A retry or lease renewal keeps the visit identity; a durable Next or operator replay creates a new identity. Custom EventKey and manual Wait must isolate visits themselves.

## 6. Engine, operations and lifecycle

Engine optionally assembles workers, operations and background services under one shared resource coordinator. It starts services, joins them and cleans up in reverse order.

```go
runtimeEngine := engine.New(engine.Config{Resources: scheduler.ResourceConfig{
    CPUSlots: 12, NetworkSlots: 32, DatabaseSlots: 8, LiveSlots: 44,
}})
stageMetrics := &metrics.Duration{}
op, err := operation.New(operation.Config[Input, Output]{
    Name: "understand", Timeout: 5 * time.Second,
    Batch: &batchConfig,
    Handle: handleOne,
    HandleMany: handleBatch,
    Resource: operation.NetworkPolicy(runtimeEngine.Resources(), modelLanes, "understand"),
    Observe: metrics.ObserveOperation(stageMetrics),
})
if err != nil { return err }

plan, err := workflow.Build(workflow.Spec[State, Result]{
    Codec: recordcodec.RecordOptions{},
    Name: "postmatch", Version: "v1", Start: "understand",
	Steps: map[string]workflow.Step[State]{
		"understand": workflow.OperationStep([]string{"finish"}, op, inputFromState, applyResult),
		"finish":     {Run: finish},
    },
    Result: resultFromState,
})
if err != nil { return err }

if err := runtimeEngine.Use(
    engine.WithManaged("understand", op),
    engine.WithWorkflow("postmatch-worker", plan, store, store, worker.Config{
        Concurrency: 12, ClaimBatch: 12, Lease: 30 * time.Second, Timeout: 20 * time.Second,
        Recovery: recovery.Policy{MaxAttempts: 5, BaseDelay: time.Second, MaxDelay: time.Minute},
        Observe: metrics.ObserveWorker(workerMetrics), Tracer: tracer,
    }),
    engine.WithService("cache-refresh", loader.Run, loader.Close),
); err != nil { return err }
return runtimeEngine.Run(serviceContext)
```

Omit Batch and HandleMany for unbatched operations. Inject resource.Budget plus MemorySize for estimated-memory admission, not a hard heap cap. WithWorkflow injects shared resources. ClaimBatch defaults to Concurrency; workers acquire capacity before claiming. Network policies may isolate provider lanes.

```go
modelClient, err := runtimeEngine.NewJSONClient(httpkit.JSONConfig{
    BaseURL: "https://model.example/v1", Timeout: 3 * time.Second,
    MaxResponseBytes: 1 << 20,
})
if err != nil { return err }
modelOp, err := httpkit.JSONOperation[ModelInput, ModelOutput](
    modelClient, "understand-model", "/understand", 3*time.Second, nil,
)
if err != nil { return err }
// Use workflow.OperationStep and register modelOp with engine.WithManaged.
```

NewJSONClient shares network permits and closes idle connections on shutdown. JSONOperation connects a typed HTTP operation to a workflow; the application provides endpoints and input/output mapping.

## 7. Concurrency, batching and observability

batch coalesces related requests within a bounded capacity and window. scheduler.Lanes isolates provider/tenant concurrency and rate-limit cooldown. Resource policies are explicit; they do not change durable claim semantics.

```go
stageMetrics := &metrics.Duration{}
worker, err := plan.NewWorker(store, store, worker.Config{
    Concurrency: 12,
    Observe: metrics.ObserveWorker(stageMetrics),
})
```

Observe callbacks must be concurrency-safe and nonblocking. metrics, tracing, diagnostics, httpkit and Gin integration are optional support packages. See [architecture](ARCHITECTURE.md) for package responsibilities.

## 8. Dynamic orchestration and iterative search

SQL uses transactional SpawnEffect; Redis uses structured Outcome.Spawn. Parent workers use the base Store and dedicated child kinds use the join-aware ChildStore. A waiting parent does not occupy a worker. WaitAll requires all terminal children; WaitAny, WaitFirstSuccess and WaitQuorum expose frozen decisions through Decision. Results still requires all terminal receipts. Timeouts do not automatically cancel remote work. ReleaseGroup requires a completed parent and terminal direct children.

Search composes Generate, Update and Stop with a child plan, using a durable Next between rounds. MaxRounds, MaxPerRound and MaxCandidates bound issued evaluations. Callbacks must tolerate replay. Use Budget for cumulative usage, Executor for provider-owned idempotent execution, and Artifact for verified evidence references. See [search](src/search/README.md), [budget](src/budget/README.md), [executor](plugins/executor/README.md) and [scientific discovery](examples/scientific-discovery/README.md).

## 9. Persistence and tuning

Spec.Codec accepts recordcodec.RecordOptions, including JSON or MessagePack and None, Gzip or Zstd compression. Record headers select decoding; decoded records are bounded to 64 MiB. Redis v3 separates scheduling metadata from binary checkpoints and results. Claim/Renew/Retry do not rewrite checkpoint bytes; completion removes the checkpoint. Old development namespaces are not migrated automatically.

Mark only pure, replayable steps ReplaySafe. Adjacent replay-safe steps may share one claim and skip intermediate checkpoints; the default maximum is eight, configurable up to 64 with MaxInlineSteps. Failures replay from the claim's initial checkpoint. This differs from durable local continuation, which commits every Next. Unchanged outcome helpers and ReuseLocalState have explicit immutability requirements.

PurgeCompleted removes up to 1,000 completed jobs and their ordinary results/events, not active or failed jobs. Register RunRetention explicitly for periodic cleanup, use globally unique IDs and ensure readers finish before retention. Join receipts have separate lifetimes. See [persistence internals](docs/PERSISTENCE.md) for detailed batching, leases, wakeups and Auto behavior.

## 10. Validation

Run from the module root. With CGO, SQLite tests execute locally. Set disposable backend credentials to exercise PostgreSQL, MySQL and Redis.

| Variable | Purpose |
|---|---|
| STEPHARBOR_POSTGRES_TEST_DSN | PostgreSQL test database |
| STEPHARBOR_MYSQL_TEST_DSN | MySQL test database with parseTime=true |
| STEPHARBOR_REDIS_TEST_ADDR | Standalone Redis host:port |

```sh
go test -shuffle=on -count=5 ./...
go test -race ./...
go test ./src/rank -run '^$' -fuzz FuzzTopKMatchesFullSort -fuzztime 10s
```

For the paced Redis load test, set STEPHARBOR_LOAD_TEST=1 and STEPHARBOR_REDIS_TEST_ADDR, then run:

```sh
go test -v -count=1 -run '^TestRedisWorkflowLoad$' ./plugins/storage/redis
```

It exercises 100/500/1000/2000/5000 jobs/s in separate three-second phases; ordinary CI uses the endpoints, full profiling is manual. GOMEMLIMIT=1GiB is a GC target, not a hard RSS limit. Results describe synthetic workflows, not external API throughput. See [validation](examples/SCENARIOS.md) and [performance](examples/PERFORMANCE.md).

## Extensions and operational boundaries

Prefer Config.Middleware, ConfigureWorker, App.Use with WithComponent(lifecycle.Manage(...)) and CustomStorage for application-level extension. See the [extension guide](docs/EXTENSIONS.md) for observation, admission, retry, component registration and storage contracts.

Reuse one App in a service: bind all plans before Start, then use Handle.Submit, Await, Status, Signal and Cancel. Cancelling a caller's wait does not cancel the durable job; complex tree cancellation resumes through durable recovery. Handle.Retry is limited to failed BindTask jobs. External effects require independent idempotency. See [tree lifecycle](docs/TREE-LIFECYCLE.md).

## Execution plan analysis

Build validates the logical graph and records the existing ReplaySafe execution permissions in `plan.ExecutionPlan()`. Each edge reports whether inline chaining is permitted by its endpoints and the configured limit; actual execution still follows the chosen outcome, cancellation, waits, effects and spawn boundaries. Branches and cycles retain their existing runtime policy. The runtime consumes the same compiled edge permissions automatically; compilation preserves existing ReplaySafe chaining and does not introduce or remove checkpoints relative to that policy.

Use `workflow.Compute(name, transform)` in Flow only for deterministic, side-effect-free transformations that tolerate replay from the preceding checkpoint, share a claim's timeout and attempt, and preserve business meaning across codec round trips. Ordinary Transform and Do remain unchanged. Explicit Step.ReplaySafe retains its existing opt-in behavior. If those guarantees cannot be made, retain ordinary durable stages. The framework cannot prove arbitrary Go callbacks equivalent. Differential tests compare representative workflows with chaining enabled and disabled; they do not prove arbitrary application code safe.

## When to use DAG

Use Workflow for internal control flow, Search for adaptive candidate decisions, Tree for recursive task ownership and DAG for dependency-driven execution across workflow instances. See the [DAG application API](docs/APPLICATION.md#dynamic-dependency-graphs) and [storage contract](src/dag/README.md).
