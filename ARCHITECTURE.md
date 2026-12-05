# Architecture / 架构设计

[README](README.md) · [Guide / 指南](GUIDE.md) · [Examples / 示例](examples/README.md)

## Layers / 分层

```mermaid
flowchart TB
  subgraph APP["Applications / 应用策略"]
    A["Recommendation / 推荐"]
    B["Research, agents, testing / 研究与测试"]
    C["ETL and services / 数据与服务"]
  end
  subgraph COMP["Composition / 通用计算组合"]
    M["matching"]
    R["retrieval + rank"]
    S["search"]
    O["orchestration"]
    M --> R
    S --> O
  end
  subgraph RUN["Shared runtime / 统一运行时"]
    W["workflow.Spec and Plan"]
    WK["worker + recovery"]
    P["Auto / Latency / Throughput"]
    SC["scheduler + resource"]
    OP["operation + batch"]
    W --> WK --> P
    WK --> SC
    W -. optional .-> OP
    OP --> SC
  end
  subgraph DATA["Durable state / 持久化"]
    Q["queue.Store"]
    SQL["queue/gorm"]
    RED["queue/redis"]
    Q --> SQL
    Q --> RED
  end
  A --> M
  B --> S
  C --> W
  M --> W
  S --> W
  O --> Q
  P --> Q
  B -.-> BU["budget"]
  B -.-> EX["executor"]
  B -.-> AR["artifact"]
  A -.-> CA["cache"]
```

| Package / 模块 | Responsibility / 职责 |
|---|---|
| workflow | Typed graph, encoding and waits / 类型图、编码、等待 |
| worker, recovery | Lease, retry, continuation, persistence policy / 租约、重试、续接、提交策略 |
| queue/gorm, queue/redis | Authoritative checkpoints, events, results / 权威状态、事件、结果 |
| orchestration | Spawn/Join, direct cancellation and group release / 派生汇聚、直接取消与回收 |
| search | Bounded Generate/Update/Stop / 有界迭代搜索 |
| matching, retrieval, rank | Candidate pipelines, pagination and TopK / 候选、分页与排序 |
| scheduler, resource | Instantaneous capacity and estimated memory / 瞬时容量与估算内存 |
| budget | Cumulative durable accounting / 累计资源记账 |
| executor, artifact | External execution and content references / 外部执行与内容引用 |
| engine, lifecycle | Optional assembly, startup and shutdown / 可选装配与生命周期 |
| operation, batch | Typed operations and bounded batching / 类型化操作与合批 |
| cache, codec, httpkit, metrics, tracing, diagnostics | Supporting primitives / 支撑组件 |

Search and matching are not separate engines. Engine is optional lifecycle/resource assembly; plans can construct workers directly. Search 与 Matching 不是独立引擎；Engine 是可选装配入口，Plan 可以直接构造 Worker。

## Shared persistence / 统一持久化

```mermaid
flowchart TD
  A["Worker: claim, execute, renew"] --> B{"Transition / 状态推进"}
  B --> C["Ordinary Store / 普通任务"]
  B --> D["ChildStore / 子任务"]
  D --> E["Join-aware terminal effect / 终态汇聚"]
  D -->|Nonterminal 非终态| F["Base adapter / 基础适配器"]
  E --> F
  C --> F
  F --> G["SQL fenced transaction"]
  F --> H["Redis atomic script"]
  G --> I["Commit then notify / 提交后通知"]
  H --> I
```

SQL shares fenced transactions, result writes, known stale-fence fallback and notifications. Redis child scripts are individually atomic even in pipelines. Ordinary jobs do not update group tables. Dedicated child kinds must use ChildStore.

SQL 共用 Fence 事务、结果写入、已知旧租约回退和通知；Redis 流水线内每个子任务脚本独立原子。普通任务不更新 Group 表，专用子任务 Kind 必须使用 ChildStore。

## Dynamic orchestration / 动态编排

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

Group identity derives from parent ID, generation and replay count. WaitAll requires all terminal children; WaitAny, WaitFirstSuccess and WaitQuorum freeze an early decision. Results still requires all terminal receipts. Explicit ReleaseGroup requires a completed parent and fully terminal direct children. Cancellation is direct only; timeout does not automatically cancel.

Group ID 由父任务 ID、代次和重放次数生成。WaitAll 等待全部终态；其余三种策略固化提前决策。Results 仍需全部终态。显式 ReleaseGroup 要求父任务完成及直接子任务全部终态。取消不递归，超时不自动取消。

## Iterative search / 多轮搜索

```mermaid
flowchart TD
  A["Durable state / 搜索状态"] --> B{"Stop or limits / 终止条件"}
  B -->|Continue 继续| C["Generate / 生成候选"]
  C --> D["Spawn and WaitAll"]
  D --> E["Ordered evaluations / 有序评价"]
  E --> F["Update / 更新"]
  F --> G["Durable Next / 下一代次"]
  G --> A
  B -->|Stop 结束| H["Final status / 最终状态"]
  D -->|Timeout 超时| I["Keep pending group / 保留待对账组"]
```

Search bounds issued evaluations, not spending. Budget handles cumulative reservations; Executor needs provider idempotency. Unknown outcomes retain reservations. Keep large evidence in artifacts, not checkpoints.

Search 限制派发评价数而非费用；Budget 负责累计预算，Executor 依赖供应商幂等契约。未知结果保留预留待对账，大型证据保存为 Artifact 引用。

## Boundaries / 能力边界

Fence is not exactly-once external execution; grouped SQL effects share rollback; Redis pipelines are not one transaction. Auto is a bounded heuristic. Resource capacity is estimated, not an RSS/GPU hard cap. Retention is explicit, without recursive GC.

Fence 不代表外部恰好一次；SQL 分组 Effect 共享回滚；Redis pipeline 非整批事务。Auto 是有界启发式，Resource 为估算容量而非 RSS/GPU 硬限制，保留策略显式管理，不自动递归回收。

See [validation](examples/SCENARIOS.md) and [performance](examples/PERFORMANCE.md). Synthetic results do not prove production SLA, market alpha or real GPU capability. 模拟场景不证明生产 SLA、金融 Alpha 或真实 GPU 能力。
