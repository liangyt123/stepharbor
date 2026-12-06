# Architecture

[简体中文](ARCHITECTURE.zh-CN.md)

[README](README.md) · [Guide](GUIDE.md) · [Examples](examples/README.md)

## Layers

```mermaid
flowchart TB
  subgraph APP["Applications"]
    A["Recommendation"]
    B["Research, agents, testing"]
    C["ETL and services"]
  end
  subgraph COMP["Composition"]
    M["matching"]
    R["retrieval"]
    S["search"]
    O["orchestration"]
    M --> R
    S --> O
  end
  subgraph RUN["Shared runtime"]
    W["workflow.Spec and Plan"]
    WK["worker + recovery"]
    P["Auto / Latency / Throughput"]
    SC["scheduler + resource"]
    OP["operation + batch"]
    ALG["rank + similarity"]
    M --> ALG
    R --> ALG
    W --> WK --> P
    WK --> SC
    W -. optional .-> OP
    OP --> SC
  end
  subgraph DATA["Durable state"]
    Q["queue.Store"]
    SQL["queue/gorm"]
    RED["queue/redis"]
    Q --> SQL
    Q --> RED
  end
  A --> M
  B --> FACADE["stepharbor Application API"]
  C --> FACADE
  FACADE --> S
  FACADE --> W
  FACADE -.-> L["engine + lifecycle"]
  L -.-> WK
  M --> W
  S --> W
  O --> Q
  P --> Q
  B -.-> BU["budget"]
  B -.-> EX["executor"]
  B -.-> AR["artifact"]
  A -.-> CA["cache"]
```

| Package | Responsibility |
|---|---|
| stepharbor | Typed handles, scoped execution, lifecycle and extension assembly |
| middleware | Attempt-level authorization, admission and observation |
| workflow | Typed graph, encoding and waits |
| worker, recovery | Lease, retry, continuation, persistence policy |
| queue/gorm, queue/redis | Authoritative checkpoints, events, results |
| orchestration | Spawn/Join, direct cancellation and group release |
| search | Bounded Generate/Update/Stop |
| plugins/matching, plugins/retrieval | Candidate pipelines and paged retrieval |
| src/rank, src/similarity | Generic TopK, filtering, vector and collection scoring |
| scheduler, resource | Instantaneous capacity and estimated memory |
| budget | Cumulative durable accounting |
| executor, artifact | External execution and content references |
| engine, lifecycle | Optional assembly, startup and shutdown |
| operation, batch | Typed operations and bounded batching |
| cache, codec, httpkit, metrics, tracing, diagnostics | Supporting primitives |

Search and matching are not separate engines. Engine is optional lifecycle/resource assembly; plans can construct workers directly.

## Shared persistence

```mermaid
flowchart TD
  A["Worker: claim, execute, renew"] --> B{"Transition"}
  B --> C["Ordinary Store"]
  B --> D["ChildStore"]
  D --> E["Join-aware terminal effect"]
  D -->|Nonterminal| F["Base adapter"]
  E --> F
  C --> F
  F --> G["SQL fenced transaction"]
  F --> H["Redis atomic script"]
  G --> I["Commit then notify"]
  H --> I
```

SQL shares fenced transactions, result writes, known stale-fence fallback and notifications. Redis child scripts are individually atomic even in pipelines. Ordinary jobs do not update group tables. Dedicated child kinds must use ChildStore.

## Dynamic orchestration

```mermaid
sequenceDiagram
  participant P as Parent worker
  participant Q as Durable queue
  participant C as Child worker
  P->>Q: Fenced Wait + Spawn
  Note over Q: Atomic checkpoint and membership
  Q-->>C: Claim child with fence
  C->>Q: Terminal result and join receipt
  Note over Q: Wake parent when join resolves
  Q-->>P: Claim resumed parent
  P->>Q: Results or Decision
  P->>Q: Next checkpoint or Complete
```

Group identity derives from parent ID, generation and replay count. WaitAll requires all terminal children; WaitAny, WaitFirstSuccess and WaitQuorum freeze an early decision. Results still requires all terminal receipts. Explicit ReleaseGroup requires a completed parent and fully terminal direct children. Scope.Cancel cancels direct children; Handle.Cancel uses a durable cascade over retained descendant groups and application recovery resumes interrupted cancellation. Timeout does not automatically cancel children. See [tree lifecycle](docs/TREE-LIFECYCLE.md).

## Iterative search

```mermaid
flowchart TD
  A["Durable state"] --> B{"Stop or limits"}
  B -->|Continue| C["Generate"]
  C --> D["Spawn and WaitAll"]
  D --> E["Ordered evaluations"]
  E --> F["Update"]
  F --> G["Durable Next"]
  G --> A
  B -->|Stop| H["Final status"]
  D -->|Timeout| I["Keep pending group"]
```

Search bounds issued evaluations, not spending. Budget handles cumulative reservations; Executor needs provider idempotency. Unknown outcomes retain reservations. Keep large evidence in artifacts, not checkpoints.

## Boundaries

Fence is not exactly-once external execution; grouped SQL effects share rollback; Redis pipelines are not one transaction. Auto is a bounded heuristic. Resource capacity is estimated, not an RSS/GPU hard cap. Retention is explicit, without recursive GC.

See [validation](examples/SCENARIOS.md) and [performance](examples/PERFORMANCE.md). Synthetic results do not prove production SLA, market alpha or real GPU capability.

See [persistence internals](docs/PERSISTENCE.md) for continuation, fencing, batching and adaptive policy details.

## Plugin boundary

`plugins/cache` owns cache policies, SWR, Ristretto/Redis adapters and vector-cache assembly. It depends on core Batch, Operation, Scheduler and Lifecycle; core must not import plugins.

Matching, retrieval, external execution and artifact storage are optional plugins under `plugins/matching`, `plugins/retrieval`, `plugins/executor`, and `plugins/artifact`. Generic ranking and similarity primitives belong to `src/rank` and `src/similarity`. Matching retains compatibility wrappers for its former mathematical helpers.

## Static computation fusion

`workflow.Build` compiles replay-safe linear edges into bounded fusion groups before workers start. `workflow.Compute` is the Flow-level opt-in; ordinary Transform and Do keep durable boundaries. The existing worker/handler executes the plan, retains logical step identities, and stops on dynamic effects, spawn, waits, terminal outcomes and errors. Branches, joins and returns to start are conservative boundaries. No second engine or static inference of arbitrary Go side effects is introduced. Inspect the eligible groups via `Plan.FusionGroups()`.
