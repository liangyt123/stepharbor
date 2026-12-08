# 架构设计

[English](ARCHITECTURE.md)

[首页](README.zh-CN.md) · [使用指南](GUIDE.zh-CN.md) · [示例](examples/README.zh-CN.md)

## 分层

```mermaid
flowchart TB
  subgraph APP["应用策略"]
    A["推荐"]
    B["研究、智能体与测试"]
    C["数据与服务"]
  end
  subgraph COMP["通用计算组合"]
    M["matching"]
    R["retrieval"]
    S["search"]
    DG["dag"]
    O["orchestration"]
    M --> R
    S --> O
  end
  subgraph RUN["统一运行时"]
    W["workflow.Spec 与 Plan"]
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
    W -. 可选 .-> OP
    OP --> SC
  end
  subgraph DATA["队列状态存储"]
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

| 模块 | 职责 |
|---|---|
| stepharbor | 类型化句柄、作用域执行、生命周期与扩展装配 |
| middleware | 执行尝试的鉴权、限流与观察 |
| workflow | 类型图、编码、等待 |
| worker, recovery | 租约、重试、续接、提交策略 |
| queue/gorm, queue/redis | 权威状态、事件、结果 |
| orchestration | 派生汇聚、直接取消与回收 |
| search | 有界迭代搜索 |
| plugins/matching, plugins/retrieval | 候选编排与分页召回 |
| src/rank, src/similarity | 通用 TopK、过滤、向量与集合评分 |
| scheduler, resource | 瞬时容量与估算内存 |
| budget | 累计资源记账 |
| executor, artifact | 外部执行与内容引用 |
| engine, lifecycle | 可选装配与生命周期 |
| operation, batch | 类型化操作与合批 |
| cache, codec, httpkit, metrics, tracing, diagnostics | 支撑组件 |

Search 与 Matching 不是独立引擎；Engine 是可选装配入口，Plan 可以直接构造 Worker。

## 执行模式

同一份类型化计划按业务需要选择执行机制，不需要重新定义工作流。

| 模式 | 入口 | 语义 |
|---|---|---|
| Direct（直接执行） | `plan.Run(ctx, input, workflow.WithMaxSteps(1024))` | 同步类型化阶段与声明分支，不使用 Queue、序列化或 Store。 |
| Memory（内存编排） | `stepharbor.Memory()` | 进程内队列编排，支持 Task、Workflow、DAG、Search、Tree、FanOut、重试及回调。 |
| Durable（持久编排） | `stepharbor.SQLite(path)`、`SQL(...)`、`Redis(...)` | 使用正确配置的持久存储，支持检查点与重启恢复。 |

```go
// Direct：无需应用或存储初始化。
result, err := plan.Run(ctx, input)

// Memory：沿用 Bind / Start / Submit / Await / Close。
app, err := stepharbor.Open(ctx, stepharbor.Config{
    Storage: stepharbor.Memory(),
    Workers: 4,
})
```

Direct 在调用者 goroutine 中运行，默认最多执行 1024 次阶段处理函数，复用声明边校验。包含 Async 阶段的计划在执行任何处理函数前拒绝；运行中返回 Wait、Spawn 或事务 Effect 也会明确报错。并发、重试、取消与外部副作用由调用方负责，可显式组合现有 Operation 与 scheduler 策略；Direct 不自动运行 Worker 中间件或恢复机制。

Memory 每次 Open 创建独立的进程内 SQLite 数据库，拥有一个执行连接与保活连接。需要 CGO 和 C 编译器，仍有 SQL、队列及序列化开销，但无需外部数据库服务或持久应用状态文件。Close 或进程退出后数据与回调丢失，不支持跨进程恢复。应限制工作量与结果保留量以控制内存。需要重启恢复或持久业务事务时选择 Durable；关闭 Memory 不会撤销外部副作用。

## 统一持久化

```mermaid
flowchart TD
  A["Worker 领取、执行与续租"] --> B{"状态推进"}
  B --> C["普通任务"]
  B --> D["子任务"]
  D --> E["终态汇聚"]
  D -->|非终态| F["基础适配器"]
  E --> F
  C --> F
  F --> G["SQL 带 Fence 事务"]
  F --> H["Redis 原子脚本"]
  G --> I["提交后通知"]
  H --> I
```

SQL 共用 Fence 事务、结果写入、已知旧租约回退和通知；Redis 流水线内每个子任务脚本独立原子。普通任务不更新 Group 表，专用子任务 Kind 必须使用 ChildStore。

## 动态编排

```mermaid
sequenceDiagram
  participant P as 父任务 Worker
  participant Q as 持久队列
  participant C as 子任务 Worker
  P->>Q: 带 Fence 等待与派生
  Note over Q: 原子保存检查点和成员关系
  Q-->>C: 领取子任务并获得 Fence
  C->>Q: 终态结果与汇聚回执
  Note over Q: 满足汇聚条件后唤醒父任务
  Q-->>P: 领取已唤醒父任务
  P->>Q: 读取完整结果或提前决策
  P->>Q: 下一检查点或完成
```

Group ID 由父任务 ID、代次和重放次数生成。WaitAll 等待全部终态；WaitAny、WaitFirstSuccess、WaitQuorum 固化提前决策。Results 仍需全部终态。显式 ReleaseGroup 要求父任务完成及直接子任务全部终态。Scope.Cancel 仅取消直接子任务；Handle.Cancel 通过持久化取消意图级联取消保留的后代任务组，由应用恢复服务继续中断的取消。超时不会自动取消子任务。详见[任务树生命周期](docs/TREE-LIFECYCLE.zh-CN.md)。

## 多轮搜索

```mermaid
flowchart TD
  A["搜索状态"] --> B{"终止条件"}
  B -->|继续| C["生成候选"]
  C --> D["派生并等待全部终态"]
  D --> E["有序评价"]
  E --> F["更新"]
  F --> G["下一代次"]
  G --> A
  B -->|结束| H["最终状态"]
  D -->|超时| I["保留待对账组"]
```

Search 限制派发评价数而非费用；Budget 负责累计预算，Executor 依赖供应商幂等契约。未知结果保留预留待对账，大型证据保存为 Artifact 引用。

## 能力边界

Fence 不代表外部恰好一次；SQL 分组 Effect 共享回滚；Redis pipeline 非整批事务。Auto 是有界启发式，Resource 为估算容量而非 RSS/GPU 硬限制，保留策略显式管理，不自动递归回收。

参见[场景验证](examples/SCENARIOS.zh-CN.md)和[性能](examples/PERFORMANCE.zh-CN.md)。模拟场景不证明生产 SLA、金融 Alpha 或真实 GPU 能力。

持久续接、Fence、合批及自适应策略详见[持久化设计](docs/PERSISTENCE.zh-CN.md)。

## 插件边界

`plugins/cache` 包含缓存策略、SWR、Ristretto/Redis 适配和向量缓存装配，依赖核心 Batch、Operation、Scheduler 与 Lifecycle；核心不得反向依赖插件。

匹配、召回、外部执行和产物存储属于可选插件，分别位于 `plugins/matching`、`plugins/retrieval`、`plugins/executor`、`plugins/artifact`。通用排序与相似度原语位于核心层 `src/rank`、`src/similarity`；Matching 保留原数学接口的兼容转发。

## 执行计划静态分析

Build 校验逻辑图，并通过 `plan.ExecutionPlan()` 提供现有 ReplaySafe 执行权限。每条边记录端点声明及阶段上限是否允许连续执行；实际路径仍由运行结果、取消、等待、事务副作用及 Spawn 决定。分支、汇合和循环沿用现有运行时策略。运行时自动使用同一份编译后的边权限；编译保持既有 ReplaySafe 连续执行策略，不额外新增或删除检查点。

Flow 中的 `workflow.Compute(name, transform)` 仅适用于确定性、无外部副作用、允许从之前检查点重放、共享一次执行超时及重试预算、且状态经过 Codec 往返保持业务语义的转换。普通 Transform、Do 不变，显式 Step.ReplaySafe 保留原有行为。不能满足契约时使用普通持久化阶段。框架无法证明任意 Go 回调等价；差分测试仅验证代表性流程。

## 独立持久化 DAG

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

DAG 编排 Workflow 实例之间的依赖，而非内部控制流。Search 负责迭代决策，Tree 负责递归派生汇聚。节点仅依赖先声明节点，因此天然无环。围栏终态、依赖释放、额度补充和下游入队共享原子事务。失败阻断待执行后代；取消封闭图并撤销在途租约。无需新增协调器任务或逐节点唤醒事件。详见 [DAG 中文说明](src/dag/README.zh-CN.md)。
