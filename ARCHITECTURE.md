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
    DG["dag"]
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
    W --> DIRECT["Plan.Run · Direct"]
    W --> WK --> P
    WK --> SC
    W -. optional .-> OP
    OP --> SC
  end
  subgraph DATA["Queued state storage"]
    Q["queue.Store"]
    GS["dag.Store"]
    GS --> SQL
    GS --> RED
    SQL["queue/gorm"]
    SQL --> MEM["Memory · SQLite"]
    SQL --> DISK["SQLite / PostgreSQL / MySQL"]
    RED["queue/redis"]
    Q --> SQL
    Q --> RED
  end
  A --> M
  B --> FACADE["stepharbor Application API"]
  C --> FACADE
  FACADE --> DG
  DG --> W
  DG --> GS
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

## Operator service and transport boundaries

HTTP infrastructure (`src/httpkit`), registered capability admission
(`src/service`), the standalone operator contract/client
(`src/service/wire`), durable graph execution (`src/dag`), and optional agent
policy (`plugins/harness`) have distinct responsibilities. Service adapts
existing typed handles; it does not own a second execution engine. Wire must
not acquire a StepHarbor runtime dependency. HTTP infrastructure and DAG must
not depend on the operator service or each other. The root facade is not a
dependency of these lower-level HTTP/DAG primitives.

Reuse transport primitives only when protocol behavior, strict decoding, limits,
authentication, endpoint restrictions, error semantics and dependency direction
are preserved. Remote observation and reconciliation are client concerns, not
graph scheduling. Independent validation at a trust boundary is not duplicate
execution. A reduction in files or LOC alone does not justify merging modules.

## Execution modes

Choose how to execute the same typed plan, rather than defining a second workflow.

| Mode | Entry | Semantics |
|---|---|---|
| Direct | `plan.Run(ctx, input, workflow.WithMaxSteps(1024))` | Synchronous typed steps and declared branches, no queue, serialization or store. |
| Memory | `stepharbor.Memory()` | Process-local queued orchestration: Task, Workflow, DAG, Search, Tree, FanOut, retries and callbacks. |
| Durable | `stepharbor.SQLite(path)`, `SQL(...)`, `Redis(...)` | Queued orchestration with persistent checkpoints and recovery when storage is configured durably. |

```go
// Direct: no application or storage setup.
result, err := plan.Run(ctx, input)

// Memory: keep the same Bind / Start / Submit / Await / Close lifecycle.
app, err := stepharbor.Open(ctx, stepharbor.Config{
    Storage: stepharbor.Memory(),
    Workers: 4,
})
```

Direct execution runs in the caller's goroutine, with a default limit of 1024 handler invocations. It reuses declared edge validation. Async steps are rejected before any handler runs; waits, spawn and transactional effects returned by a handler fail explicitly. The caller owns concurrency, retry policy, cancellation and external effects; existing Operation and scheduler policies can be composed explicitly. No automatic Worker middleware or recovery is provided in Direct mode.

Memory uses an owned, private in-memory SQLite database per Open, with a single execution connection and a lifetime anchor. It requires CGO and a C compiler, and still incurs SQL, queue and codec overhead. No external database service or persistent application-state file is needed. Data and callbacks are lost on Close or process exit; there is no cross-process recovery. Bound workload and retained results to control memory usage. Use Durable for restart recovery or persistent business transactions. External effects are not rolled back by closing a Memory application.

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

## Execution plan analysis

Build validates the logical graph and records the existing ReplaySafe execution permissions in `plan.ExecutionPlan()`. Each edge reports whether inline chaining is permitted by its endpoints and the configured limit; actual execution still follows the chosen outcome, cancellation, waits, effects and spawn boundaries. Branches and cycles retain their existing runtime policy. The runtime consumes the same compiled edge permissions automatically; compilation preserves existing ReplaySafe chaining and does not introduce or remove checkpoints relative to that policy.

Use `workflow.Compute(name, transform)` in Flow only for deterministic, side-effect-free transformations that tolerate replay from the preceding checkpoint, share a claim's timeout and attempt, and preserve business meaning across codec round trips. Ordinary Transform and Do remain unchanged. Explicit Step.ReplaySafe retains its existing opt-in behavior. If those guarantees cannot be made, retain ordinary durable stages. The framework cannot prove arbitrary Go callbacks equivalent. Differential tests compare representative workflows with chaining enabled and disabled; they do not prove arbitrary application code safe.

## Independent dependency graphs

```mermaid
flowchart TD
  A[BindDAG / GraphHandle] --> G[dag.Store]
  G --> S[SQL graph tables]
  G --> R[Redis native graph keys]
  S --> Q[Existing fenced queue]
  R --> Q
  Q --> W[Existing Worker]
  W --> T[Terminal transition and result]
  T --> G
  G --> N[Release ready children within permits]
  N --> Q
```

DAG connects workflow instances, rather than the control flow inside a Workflow. Search owns iterative decisions; Tree owns recursive spawn/join. Nodes depend on earlier declarations, excluding cycles by construction. Fenced completion, dependency release, permit refill and downstream enqueue commit atomically. Failure blocks reachable pending descendants; cancellation seals the graph and revokes admitted leases. No additional coordinator job or per-node wakeup event is needed for graph scheduling. See [DAG](src/dag/README.md).
