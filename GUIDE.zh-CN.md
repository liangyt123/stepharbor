# 使用指南

[English](GUIDE.md)

应用提供数据源和领域策略。StepHarbor 负责验证工作流、持久化任务状态、管理并发与重试、保护租约以及等待回调。

可运行的示例见[示例索引](examples/README.zh-CN.md)，完整架构见[架构设计](ARCHITECTURE.zh-CN.md)。持久化实现细节见[持久化设计](docs/PERSISTENCE.zh-CN.md)。

新建独立 Go 工程请先阅读[团队接入指南](docs/CONSUMER.zh-CN.md)。以下 API 片段使用 `preset`（`github.com/liangyt123/stepharbor/plugins/storage/preset`）；需要持久工作流 Codec 时使用 `recordcodec`（`github.com/liangyt123/stepharbor/plugins/codec/record`）。

## 执行模式

同一份类型化计划按业务需要选择执行机制，不需要重新定义工作流。

| 模式 | 入口 | 语义 |
|---|---|---|
| Direct（直接执行） | `plan.Run(ctx, input, workflow.WithMaxSteps(1024))` | 同步类型化阶段与声明分支，不使用 Queue、序列化或 Store。 |
| Memory（内存编排） | `preset.Memory()` | 进程内队列编排，支持 Task、Workflow、DAG、Search、Tree、FanOut、重试及回调。 |
| Durable（持久编排） | `preset.SQLite(path)`、`preset.SQL(...)`、`preset.Redis(...)` | 使用正确配置的持久存储，支持检查点与重启恢复。 |

```go
// Direct：无需应用或存储初始化。
result, err := plan.Run(ctx, input)

// Memory：沿用 Bind / Start / Submit / Await / Close。
app, err := stepharbor.Open(ctx, preset.Memory(preset.WithWorkers(4)))
```

Direct 在调用者 goroutine 中运行，默认最多执行 1024 次阶段处理函数，复用声明边校验。包含 Async 阶段的计划在执行任何处理函数前拒绝；运行中返回 Wait、Spawn 或事务 Effect 也会明确报错。并发、重试、取消与外部副作用由调用方负责，可显式组合现有 Operation 与 scheduler 策略；Direct 不自动运行 Worker 中间件或恢复机制。

Memory 每次 Open 创建独立的进程内原生事务存储，不执行 SQL，无需外部数据库服务或持久应用状态文件。Close 或进程退出后数据与回调丢失，不支持跨进程恢复。应限制工作量与结果保留量以控制内存。需要重启恢复或持久 SQL 业务事务时选择 Durable；关闭 Memory 不会撤销外部副作用。

## 0. 先选择业务表达方式

从仓库根目录运行 `go run ./examples/quickstart/task`。需要 Go 1.25+，SQLite 示例需要 CGO 和 C 编译器。

```go
result, err := stepharbor.RunTask(ctx, preset.SQLite("app.db"), "double", "1", "job-001", 21,
    func(ctx context.Context, n int) (int, error) {
        return n * 2, nil
    })
```

`ctx` 是有截止时间的调用上下文，需处理 err；片段在导入 context、stepharbor 与 preset 后放入函数中执行。结果为 42；同一数据库中重复逻辑 ID 不会自动重新执行。

| 场景 | 推荐入口 | 学习示例 |
|---|---|---|
| 单任务 | RunTask | [任务](examples/quickstart/task/main.go) |
| 顺序或分支流程 | Flow + RunFlow | [流水线](examples/quickstart/pipeline/main.go) · [条件分支](examples/quickstart/main.go) |
| 多轮计算 | RunSearch | [自动优化](examples/auto-optimizer/README.zh-CN.md) |
| 递归任务树 | RunTree | [递归研究场景](examples/deep-research/README.zh-CN.md) |
| 动态依赖、多父汇合 | BindDAG | [深度研究 DAG](examples/deep-research/README.zh-CN.md) |
| 一轮并行分发 | FanOut + Handle | [群聊](examples/group-chat/README.zh-CN.md) |
| 长期服务及多个工作流 | Open / Bind / Start / Close | [支付](examples/payment/README.zh-CN.md) |
| 无状态计算 | plugins/matching、plugins/retrieval、src/rank、src/similarity | [语音匹配](examples/voice-matching/README.zh-CN.md) |

先阅读 [Application API](docs/APPLICATION.zh-CN.md)。普通顺序流程不需要自己构建 Steps map：

```go
plan, err := workflow.Flow(recordcodec.RecordOptions{}, "greeting", "1", func(s string) string { return s },
    workflow.Transform("normalize", func(_ context.Context, s string) (string, error) {
        return strings.TrimSpace(s), nil
    }),
    workflow.Transform("greet", func(_ context.Context, s string) (string, error) {
        return "Hello, " + s + "!", nil
    }),
)
// 检查 err 后调用 stepharbor.RunFlow(ctx, cfg, plan, id, input)。
```

Transform 处理普通状态变换，Do 返回显式 Outcome，Await 声明异步回调。用 `Stage.To` 声明允许的后续步骤，再用 `GoTo` 选择目标。Flow 默认保留各阶段的持久化边界，只有显式使用 Compute 才允许内联。Spec 提供引擎元数据和高级执行策略。

## 1. 定义可读的推荐流程

状态需要能够被选定的序列化协议编解码。默认使用 MessagePack，达到 1 KiB 时尝试 Zstd 快速压缩，仅当至少节省 12.5% 时保留压缩结果。步骤边、分支和结束条件都集中在一个 `workflow.Spec` 中。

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

同步步骤统一返回 `workflow.Outcome[State]`：用 `workflow.Continue(state)` 沿唯一边前进，用 `workflow.GoTo(state, "step")` 选择已声明的边，用 `workflow.Complete(state)` 结束。分支步骤必须显式选择边。构建会检查步骤名、入口、边和不可达步骤。

`plan.Mermaid()` 可直接生成流程图文本，适合放进设计文档或 PR 描述。
需要统一 timeout/batch/resource/metrics 的步骤可用 `workflow.OperationStep(...)` 包装 `operation.Operation`；再通过 `lifecycle.Manage(op)` 将它的 processor 纳入服务启动和关闭。
需要跨持久 job 延续 trace 时，在 `workflow.Spec.Propagator` 注入传播器；框架把 carrier 存入 job，在 worker 领取后恢复上下文。Operation 和 Worker 可注入 provider-neutral tracer，应用可以用 OpenTelemetry adapter 实现这两个接口。

## 2. 构建候选检索策略

`retrieval.Strategy` 把分片分页、资格过滤、打分和 Top-K 合并起来。应用可设置 `PageSize` 和扫描并发；未设置时 page size 默认 100、并发默认 4。扫描全量分片时只在内存中保留前 K 个结果和当前页。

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

将排序策略接入持久流程时，可用 `retrieval.TopKStep([]string{"finish"}, strategy, 20, queryFromState, saveRanked)` 生成 typed workflow step。步骤名由 `Steps` map 的 key 提供；传入状态到 query 的投影、候选写回函数和下一步名称，避免应用重复写召回/排序胶水代码。

数据源实现 `retrieval.ShardedSource[Query, Person]`，提供分片列表和游标分页。用稳定游标避免重复或漏项；过滤和打分策略由业务提供。分片全量扫描可控制内存和单次查询规模，但总耗时仍取决于分片数和数据量。

## 3. 高级：原生事务与持久化 Worker

`queue.Store` 使用 opaque `queue.Transaction`。框架不要求事务是 `*sql.Tx`；存储适配器可以用 GORM 原生的 `*gorm.DB` 事务。Store 契约要求所有状态推进、重试和失败写入都验证当前 fence。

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
	// 可在此处用 tx.(*gorm.DB) 写入应用请求记录。
	return plan.Enqueue(ctx, store, tx, jobID, userID, State{UserID: userID}, time.Now())
})
if err != nil { return err }

go worker.Run(serviceContext)
```

工作流 job 和应用请求记录可在同一个事务中提交。`Plan.NewWorker` 用一个 worker 处理流程的所有步骤；每次推进会通过 Store 原子保存新步骤和状态。关闭服务时取消 `serviceContext`，worker 会停止接单并让未完成 lease 由后续恢复。

不需要 Redis 时省略 `EnableOutbox`、`Outbox` 和 notifier，worker 直接轮询 GORM Store。启用 Redis 后，Outbox 与 job transition 同事务写入；Worker 自动运行 Outbox 发布循环，Redis Streams 只唤醒 worker。每个 worker 实例应使用稳定且唯一的 `ConsumerID`，从而各自收到唤醒；worker 仍从持久 Store claim，丢失或裁剪的通知由轮询恢复。通知可能重复，持久状态和 fence token 决定实际执行权。

失败任务可用 `recovery.Manager` 分页查看并显式重放。重放会将状态改回 ready、清零本轮 attempt、增加 replay count 和 fence，并与 Outbox wakeup 原子提交。`recovery.HTTPHandler` 提供可选的失败列表/重放 HTTP 路由，应用注入授权判断：

```go
recoveryAdmin := recovery.Manager{Store: store, Kind: "people.*", Version: "v1"}
failed, err := recoveryAdmin.Failed(ctx, "", 100)
if err != nil { return err }
if len(failed) > 0 {
    if err := recoveryAdmin.Replay(ctx, failed[0].ID); err != nil { return err }
}
```

### Worker 性能配置

普通使用者只需要设置 `Concurrency`，并按业务需求设置 Lease、
Timeout、重试策略等可靠性参数。默认无需调节任何 Batch 参数：

```go
w, err := plan.NewWorker(store, events, worker.Config{
    Concurrency: 8,
    Performance: worker.Auto, // 可省略
})
```

| 性能偏好 | 适用场景 | 当前实现 |
| --- | --- | --- |
| Auto（默认） | 通用业务，不确定如何选 | 所有可自适应的 Store 默认直接提交，持续并发后探测合批 |
| Latency | 在线业务、实时交互 | 直接持久化，避免人为合批等待 |
| Throughput | 持续高负载、AI Harness、批量任务 | 使用有界合批；不支持 BatchApplier 的 Store 仍直接执行 |

Auto 以同 Runner A/B 实验选择的策略启动，并对无 Effect、非 Wait 的 Apply 与 Advance 独立进行保守在线探测，不保证所有负载都获得同样收益。
选项不会改变 fence、租约、重试、业务 Effect 的单任务原子性，
也不会自动把普通 Effect 转成共享事务。共享回滚必须由业务显式选择。

高级调优时才需要 `ClaimBatch`、`ApplyBatch`、`ApplyDelay`、
`AdaptiveApply`、`AdaptiveAdvance`、`PersistenceShards`、
`DisableBatchAdvance`、`DisableBatchEffects`、`PollMin`、
`MaxLocalSteps`。显式设置合批参数时 Auto 会保留该调优意图。
`Performance` 是唯一的性能模式入口，可选择 Auto / Latency / Throughput。
显式冲突（例如 Latency + ApplyBatch=8、Throughput + ApplyBatch=1）
在构造 Worker 时返回错误。可靠性相关配置不属于性能预设。

### Redis 持久化后端

使用独立 Redis 实例时，可以把 `redisqueue.Store{Client: client, Prefix: "people"}` 同时传给 `plan.NewWorker` 的 store 和 events 参数。这里的 `redisqueue` 指 `github.com/liangyt123/stepharbor/plugins/storage/redis`。这个 Store 负责保存步骤状态、调度时间、租约、回调和结果，也支持查询与重放失败任务。Worker 直接轮询 Store。需要 Redis Streams 唤醒 SQL worker 时，使用同包的 `Notifier`。

Redis Store 的 `Transact` 暂存 `Enqueue` 和 `EmitEvent` 写入，由 Redis 一次校验和提交。包含 `Transition.Effect` 的流程使用 SQL Store 保留同事务业务写入语义。Redis Store 针对单实例，支持结构化 Outcome.Spawn，但不支持任意应用事务 Effect。任务和回调默认长期保留，可显式清理已完成任务。用独立实例配置 AOF、持久卷与 `noeviction` 时，应为任务积累留出内存容量。

SQLite 和 Redis 的运行步骤见 [持久化审批](examples/durable-review/README.zh-CN.md)。

## 4. 缓存

缓存已整体迁入 [`plugins/cache`](plugins/cache/README.md)。向量缓存可直接使用 `github.com/liangyt123/stepharbor/plugins/cache/vectors`，通过 `App.Use 配合 WithComponent(lifecycle.Manage(...))` 或 `engine.WithManaged` 管理生命周期。

`cache` 提供 typed SWR、请求合并、批量回源和 read-through 策略；存储由注入的回调或 `plugins/cache/ristretto` 提供。Redis read-through 在 `plugins/cache/redis`，可以关闭缓存而保留权威数据源读取。SWR 后台刷新需要随服务生命周期调用 `Run(ctx)`。

业务只依赖 `cache.BatchLoader[Scope, Key, Value]` 的 `GetMany`。生产环境可注入 `ristretto.ScopedLoader`，测试或 mock 环境可注入普通 map 实现；回源始终是显式传入的 `load(ctx, scope, keys)` 回调。

多级缓存由回调逐层组合，`BatchReader` 自己不持有 backend 或锁：

```go
reader, err := cache.NewScopedReader[int, string, Person](cache.BatchPolicy[cache.ScopedKey[int, string], Person]{
    Tiers: []cache.BatchTier[cache.ScopedKey[int, string], Person]{localRistretto.Tier(), rediscache.TierWithKey(redisLoader, encodeScopedKey)},
    Load: loadPeopleFromDB,
})
```

读取顺序是 L1 → Redis → 数据源；低层命中会回填前面的层，数据源命中会回填所有层。每层都由 `Lookup`/`Fill` 回调提供，mock 可以直接替换任意一层。需要 SWR 和请求合并时再用 `ScopedLoader`；基础多级读路径不强制带上刷新队列或 singleflight 锁。

`ScopedLoader` 的 stale 命中会立即返回旧值，并由 `Run(ctx)` 异步回源刷新。Ristretto 写入用短时、有数量上限的 shadow 记录跨过异步 admission 窗口；删除用 tombstone 避免旧值复活。Redis loader 可用 `WithInvalidation(stream, nodeID)` 将写入和失效事件一起提交；每个进程运行一个 `rediscache.Invalidator`，通过独立 consumer group 广播失效到本地缓存。`nodeID` 必须是实例唯一标识。事件流有长度上限，缓存仍需 TTL 作为失效丢失时的最终边界，不能承担权威数据正确性。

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

## 5. 外部回调

把 `workflow.Step.Async` 用于需要等待外部事件的步骤。回调入口先完成鉴权，再在应用事务中调用 `queue.Events.EmitEvent`。事件写入和 job 唤醒由同一适配器保证原子性；重复相同事件应幂等，冲突或超时事件应返回错误。

```go
{
	Name: "review", Next: []string{"rank"},
	Async: &workflow.Async[State]{
		Start: func(ctx context.Context, step workflow.StepContext, state State, key string) error {
			// 将 key 作为外部请求的幂等键。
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

## 6. Engine、Operation 与生命周期

`engine.Engine` 是统一装配入口：共享 Scheduler resources，注册 Workflow worker、Operation 和后台服务；Engine 负责启动、join 和逆序清理。Workflow 步骤可以通过 `OperationStep` 复用短任务的 batch/timeout/resource/metrics 策略：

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

不需要批处理时省略 `Batch` 和 `HandleMany`。内存敏感的操作可注入 `resource.Budget` 和 `MemorySize` 估算值；预算是准入控制，不是 Go 堆硬限制。`WithWorkflow` 自动使用 Engine 共享的 Resource coordinator；Provider lane 可通过 `operation.NetworkPolicy` 注入 Operation。无需手动启停 worker、SWR refresh loop 或关闭顺序。

`worker.Config.ClaimBatch` 控制每次从 durable Store 领取的上限，缺省为 `Concurrency`。Worker 在共享资源准入后批量 claim，并并发执行这批 job；不配置共享 Resources 时仍受 `Concurrency` 限制。`Engine.NewJSONClient` 创建共享 network slots 的通用 JSON POST 客户端，并在 Engine 关闭时回收空闲连接：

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
// 在流程中使用 workflow.OperationStep，并通过 engine.WithManaged 注册 modelOp。
```

因此 HTTP 请求本身也走 `Engine → Operation → Workflow` 的框架执行路径，统一受 Operation timeout/观测和 Engine network slots 管理；应用只提供 endpoint、输入输出类型及状态映射。

## 7. 并发、批处理与观测

通用 `batch` 可合并高频同类请求，`scheduler.Lanes` 可按模型供应商或租户限制并发并响应限流冷却；这些策略由应用按资源边界注入，不与 queue claim 耦合。`worker.Config.Observe` 能把每次步骤执行耗时和错误交给指标层：

```go
stageMetrics := &metrics.Duration{}
worker, err := plan.NewWorker(store, store, worker.Config{
    Concurrency: 12,
    Observe: metrics.ObserveWorker(stageMetrics),
})
```

`matching` 提供召回、粗排与精排组合；`rank` 提供无反射 Top-K；`codec` 提供 embedding 向量二进制编解码。HTTP/Gin、pprof diagnostics 是可选边界包，不是 queue/workflow 的依赖。

## 包职责

- `engine`：装配 worker、Operation 和后台服务，共享调度资源并管理进程生命周期。
- `batch`：合并请求并控制批量处理的容量与窗口。
- `scheduler`：控制并发准入、任务槽位和供应商或租户隔离。
- `operation`：绑定类型化处理函数与超时、批处理和观测策略。
- `lifecycle`：管理服务启动、退出等待和清理。
- `resource`：按预计内存用量为任务分配预算。
- `recovery`：定义重试与退避，查询和重放失败任务。
- `cache`：typed SWR、请求合并、read-through 和 Redis/Ristretto 适配器。
- `plugins/matching`、`plugins/retrieval`：编排检索与重排、分页扫描与粗筛。核心层 `src/rank`、`src/similarity` 提供通用 Top-K、向量与集合评分。
- `codec`：类型化状态、结果、向量与版本化记录编码。
- `orchestration`：动态 Spawn/Join、提前决策、直接取消与显式 Group 回收。
- `search`：基于同一 Workflow 的泛型 Generate/Update/Stop。
- `budget`：独立累计资源预留与结算。
- `executor`、`artifact`：外部执行契约与不可变内容引用。
- `workflow`：typed 流程图、步骤结果和异步等待定义。
- `worker`：有界 worker、handler timeout、lease 续期和失败策略。
- `queue`：持久化契约、任务模型和原子 transition。
- `queue/gorm`：基于 GORM 的 SQL 持久化适配器。
- `queue/redis`：单实例 Redis 持久化适配器，以及可独立使用的 Streams 唤醒器。
- `metrics`、`tracing`、`diagnostics`：指标导出、trace carrier/span adapter、资源快照和独立 pprof listener。
- `httpkit`：可选 HTTP/Gin 边界、请求解码和服务生命周期。

框架源码位于 `src/`，例如 `github.com/liangyt123/stepharbor/src/workflow`。可运行应用位于 `examples/`。


## 验证

在仓库根目录运行 `go test ./...`。启用 CGO 时，持久化契约测试会自动运行 SQLite。给测试库设置下列环境变量后，同一套测试也会验证 PostgreSQL、MySQL 和单实例 Redis，并在有 Redis 时验证 SQL outbox 的 Streams 通知。

| 环境变量 | 值 |
| --- | --- |
| `STEPHARBOR_POSTGRES_TEST_DSN` | PostgreSQL 测试库 DSN |
| `STEPHARBOR_MYSQL_TEST_DSN` | MySQL 测试库 DSN，包含 `parseTime=true` |
| `STEPHARBOR_REDIS_TEST_ADDR` | Redis 测试实例的 `host:port` |

```sh
go test -shuffle=on -count=5 ./...
go test -race ./...
go test ./src/rank -run '^$' -fuzz FuzzTopKMatchesFullSort -fuzztime 10s
```

## 持久化记录编码

`workflow.Spec.Codec` 使用 `recordcodec.RecordOptions`，零值默认 MessagePack + 自适应 Zstd。可独立选择 `recordcodec.JSON`、`recordcodec.MessagePack` 与 `recordcodec.None`、`recordcodec.Gzip`、`recordcodec.Zstd`。例如 `recordcodec.RecordOptions{Encoding: recordcodec.MessagePack, Compression: recordcodec.Gzip, CompressMinBytes: 4096}`。状态与结果使用同一套带版本的二进制记录；队列后端保存原始记录字节，回调事件仍由业务定义。最大解码记录为 64 MiB，解码按记录头选择算法。SQL/Redis 低层结果读取也接受原始 JSON。Redis v3 将调度元数据与原始二进制 checkpoint/result 分开存储；回调通过 Lua cmsgpack 保存二进制数据。Claim/Renew/Retry 不重写 checkpoint，完成时删除 checkpoint。v3 使用独立 Redis key 命名空间，不会自动读取旧版 Redis 任务；新部署无需迁移。运行 `go test -bench BenchmarkRecord -benchmem ./plugins/codec/record` 对比格式、存储字节及分配。

## 纯计算步骤直接流转

为无外部副作用、可从上一个持久检查点安全重放的同步步骤设置 `ReplaySafe: true`。连续两个 replay-safe 步骤可共享一次 Claim，在内存传递 typed state，不经过中间编解码或持久化。遇到未标记步骤、异步步骤、Wait、事务 Effect、Complete 或步数上限即停止。默认每次 Claim 最多执行 8 个步骤；`Spec.MaxInlineSteps: 1` 禁用，最大 64。失败或进程退出时从本次 Claim 的起始检查点重放，重试计数属于该检查点；不得将外部 API 写操作或不可重放步骤标记为 ReplaySafe。每个步骤仍需遵守 context deadline。通过 `go test -bench BenchmarkInlineSteps -benchmem ./src/workflow` 比较 handler 开销（非数据库端到端吞吐）。

## 回调轮次与幂等

默认 Async 回调键为 `workflow.CallbackKey(jobID, step, generation, replayCount)`。Generation 在每次持久 Next 时递增，Lease 重新领取、重试和等待唤醒不会改变；人工 Replay 增加 replayCount。相同轮次的 Start 重试使用相同键，循环重新进入步骤或人工重放使用不同键。外部服务必须使用实际传入的 key 作为幂等键和回调键。自定义 Async.EventKey 与手工 workflow.Wait 的调用方负责轮次隔离。

## Redis 已完成任务保留策略

`store.PurgeCompleted(ctx, cutoff, limit)` 按完成时间删除最多 1000 个任务及对应结果与回调 inbox；不会删除 active/failed 任务。回调按 job 分 Hash，完成索引按时间排序，避免全库扫描。需要定时回收时显式注册 `store.RunRetention(ctx, 7*24*time.Hour, time.Minute, 500)`（业务需处理返回错误）；默认不删除历史结果。开启后必须使用永不复用的全局唯一 job ID，例如 UUID，并确保结果查询和回调重试所需的保留窗口不超过 retention。v3 使用新命名空间，不迁移此前开发版本数据。

## 批量提交

在 Performance 选择合批且 Store 支持 `queue.BatchApplier` 时，Worker 对成功 transition 启用合批（默认批容量不超过 16 与 Concurrency，实际收集窗口随策略而异）。普通用户选择 Latency 即可禁用。高级兼容选项 `ApplyBatch: 1` 同样禁用。Redis 使用 EvalSha pipeline，每个 Lua transition 独立原子、独立 fence 校验及结果；不是整批事务。NOSCRIPT 单独回退脚本加载；其他不确定写入由 lease 恢复。SQL 支持无 Effect 的 Next/Complete 共享有界事务；显式 BatchEffect / GroupedEffect 也可共享事务及回滚。普通非 opt-in Effect、Wait、Outbox 仍独立 Apply。动态子任务使用 Join 感知终态提交。共享资源执行等待提交时释放 CPU scope，仍占用 live permit。

## 空闲自适应轮询

Worker 默认从 2ms（或更短的 Poll）开始空闲轮询，连续空领取指数退避至 Poll（默认 100ms）；成功领取时恢复 PollMin。没有 Notifier 时，本地任务提交完成会立即唤醒空闲等待。可通过 PollMin 和 Poll 调节延迟与空转开销，设置相同值恢复固定轮询。仍以 Concurrency、ClaimBatch 和共享 live permit 为领取上限；这不是动态扩容或入口限流。

## 阶梯负载测试

设置 STEPHARBOR_LOAD_TEST=1 与 STEPHARBOR_REDIS_TEST_ADDR，运行 `go test -v -count=1 -run '^TestRedisWorkflowLoad$' ./plugins/storage/redis`。测试通过真实 Worker、Redis、MessagePack/Zstd 和三个 ReplaySafe 步骤执行 100/500/1000/2000/5000 jobs/s 的 3 秒独立负载。生产端每 10ms 批量提交，最多 4096 未确认任务，显式统计背压拒绝与错过的计划提交；按成功 Apply 应答计算完成数与延迟。常规 CI 自动运行 100/5000 jobs/s 端点；完整阶梯与业务 profiles 使用手动 Performance workflow。GOMEMLIMIT=1GiB 是 Go GC 软目标，并非进程 RSS 硬限制；结果为合成任务吞吐，不代表 HTTP 或外部模型性能。

## 动态编排与多轮搜索

SQL 使用事务 SpawnEffect，Redis 使用结构化 Outcome.Spawn。父 Worker 使用基础 Store，子任务 Kind 使用感知汇聚的 ChildStore。父任务持久等待时不占用 Worker。WaitAll 等待全部终态；WaitAny、WaitFirstSuccess、WaitQuorum 通过 Decision 读取冻结快照，Results 仍要求全部终态。超时不自动取消直接子任务，更不保证远端执行终止。显式 ReleaseGroup 要求父任务完成且直接子任务全部终态。

Search 将 Generate、Update、Stop 与现有子流程组合；轮次间以持久 Next 切换代次，使用 MaxRounds、MaxPerRound 与 MaxCandidates 限制派发量。回调可重放，不执行非幂等副作用。累计费用与实验预算使用 Budget；Executor 需要提供幂等执行服务，Artifact 保存可校验的证据引用。参见[搜索](src/search/README.zh-CN.md)、[预算](src/budget/README.zh-CN.md)、[外部执行](plugins/executor/README.zh-CN.md)与[科研示例](examples/scientific-discovery/README.zh-CN.md)。

## 扩展开发与运行边界

应用级扩展优先使用 Config.Middleware、ConfigureWorker、App.Use 配合 WithComponent(lifecycle.Manage(...)) 与 CustomStorage。详见 [扩展开发指南](docs/EXTENSIONS.zh-CN.md)，包含观察、准入、重试、组件注册和第三方存储契约。

在服务端复用一个 App：先绑定全部计划，再 Start，使用 Handle.Submit、Await、Status、Signal、Cancel。取消调用方等待不取消持久任务；复杂任务树取消通过持久化恢复继续执行。只有 BindTask 的失败任务支持 Handle.Retry。外部副作用须有独立幂等保障。参见 [任务树生命周期](docs/TREE-LIFECYCLE.zh-CN.md)。

## 执行计划静态分析

Build 校验逻辑图，并通过 `plan.ExecutionPlan()` 提供现有 ReplaySafe 执行权限。每条边记录端点声明及阶段上限是否允许连续执行；实际路径仍由运行结果、取消、等待、事务副作用及 Spawn 决定。分支、汇合和循环沿用现有运行时策略。运行时自动使用同一份编译后的边权限；编译保持既有 ReplaySafe 连续执行策略，不额外新增或删除检查点。

Flow 中的 `workflow.Compute(name, transform)` 仅适用于确定性、无外部副作用、允许从之前检查点重放、共享一次执行超时及重试预算、且状态经过 Codec 往返保持业务语义的转换。普通 Transform、Do 不变，显式 Step.ReplaySafe 保留原有行为。不能满足契约时使用普通持久化阶段。框架无法证明任意 Go 回调等价；差分测试仅验证代表性流程。

## 何时使用 DAG

Workflow 表达内部控制流，Search 表达自适应候选决策，Tree 表达递归子任务所有权，DAG 表达 Workflow 实例之间的依赖。参见 [应用 API](docs/APPLICATION.zh-CN.md) 与 [DAG 中文说明](src/dag/README.zh-CN.md)。
