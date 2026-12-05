# StepHarbor 使用指南

应用提供数据源和领域策略。StepHarbor 负责验证工作流、持久化任务状态、管理并发与重试、保护租约以及等待回调。

可运行的示例见 [双语索引](examples/README.md)，完整架构见 [ARCHITECTURE](ARCHITECTURE.md)。后半部分保留历史持久化演进记录，当前行为以代码和架构为准。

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

## 3. 执行持久化 workflow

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
`MaxLocalSteps`。旧字段保持源码兼容；显式设置合批参数时 Auto
会保留该调优意图。已有 `PersistenceMode` 标记为 deprecated，
迁移时用 Auto / Latency / Throughput 替代，不要同时配置两套入口。
显式冲突（例如 Latency + ApplyBatch=8、Throughput + ApplyBatch=1）
在构造 Worker 时返回错误。可靠性相关配置不属于性能预设。

### Redis 持久化后端

使用独立 Redis 实例时，可以把 `redisqueue.Store{Client: client, Prefix: "people"}` 同时传给 `plan.NewWorker` 的 store 和 events 参数。这里的 `redisqueue` 指 `stepharbor/src/queue/redis`。这个 Store 负责保存步骤状态、调度时间、租约、回调和结果，也支持查询与重放失败任务。Worker 直接轮询 Store。需要 Redis Streams 唤醒 SQL worker 时，使用同包的 `Notifier`。

Redis Store 的 `Transact` 暂存 `Enqueue` 和 `EmitEvent` 写入，由 Redis 一次校验和提交。包含 `Transition.Effect` 的流程使用 SQL Store 保留同事务业务写入语义。Redis Store 针对单实例，支持结构化 Outcome.Spawn，但不支持任意应用事务 Effect。任务和回调默认长期保留，可显式清理已完成任务。用独立实例配置 AOF、持久卷与 `noeviction` 时，应为任务积累留出内存容量。

SQLite 和 Redis 的运行步骤见 [Durable review](examples/durable-review/README.md)。

## 4. 缓存

`cache` 提供 typed SWR、请求合并、批量回源和 read-through 策略；存储由注入的回调或 `cache/ristretto` 提供。Redis read-through 在 `cache/redis`，可以关闭缓存而保留权威数据源读取。SWR 后台刷新需要随服务生命周期调用 `Run(ctx)`。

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
    Name: "postmatch", Version: "v1", Start: "understand",
	Steps: map[string]workflow.Step[State]{
		"understand": workflow.OperationStep([]string{"finish"}, op, inputFromState, applyResult),
		"finish":     {Run: finish},
    },
    Result: resultFromState,
})
if err != nil { return err }

if err := runtimeEngine.Use(
    engine.WithOperation("understand", op),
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
// 在流程中使用 workflow.OperationStep，并通过 engine.WithOperation 注册 modelOp。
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
- `matching`、`retrieval`、`rank`：分别负责编排检索与重排、分页扫描与粗筛、通用 Top-K。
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

框架源码位于 `src/`，例如 `stepharbor/src/workflow`。可运行应用位于 `examples/`。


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

`workflow.Spec.Encoding` 使用 `codec.RecordOptions`，零值默认 MessagePack + 自适应 Zstd。可独立选择 `codec.JSON`、`codec.MessagePack` 与 `codec.None`、`codec.Gzip`、`codec.Zstd`。例如 `codec.RecordOptions{Encoding: codec.MessagePack, Compression: codec.Gzip, CompressMinBytes: 4096}`。状态与结果使用同一套带版本的二进制记录；队列后端保存原始记录字节，回调事件仍由业务定义。最大解码记录为 64 MiB，解码按记录头选择算法。SQL/Redis 低层结果读取也接受原始 JSON。Redis v3 将调度元数据与原始二进制 checkpoint/result 分开存储；回调通过 Lua cmsgpack 保存二进制数据。Claim/Renew/Retry 不重写 checkpoint，完成时删除 checkpoint。v3 使用独立 Redis key 命名空间，不会自动读取旧版 Redis 任务；新部署无需迁移。运行 `go test -bench BenchmarkRecord -benchmem ./src/codec` 对比格式、存储字节及分配。

## 纯计算步骤直接流转

为无外部副作用、可从上一个持久检查点安全重放的同步步骤设置 `ReplaySafe: true`。连续两个 replay-safe 步骤可共享一次 Claim，在内存传递 typed state，不经过中间编解码或持久化。遇到未标记步骤、异步步骤、Wait、事务 Effect、Complete 或步数上限即停止。默认每次 Claim 最多执行 8 个步骤；`Spec.MaxInlineSteps: 1` 禁用，最大 64。失败或进程退出时从本次 Claim 的起始检查点重放，重试计数属于该检查点；不得将外部 API 写操作或不可重放步骤标记为 ReplaySafe。每个步骤仍需遵守 context deadline。通过 `go test -bench BenchmarkInlineSteps -benchmem ./src/workflow` 比较 handler 开销（非数据库端到端吞吐）。

## 回调轮次与幂等

默认 Async 回调键为 `workflow.CallbackKey(jobID, step, generation, replayCount)`。Generation 在每次持久 Next 时递增，Lease 重新领取、重试和等待唤醒不会改变；人工 Replay 增加 replayCount。相同轮次的 Start 重试使用相同键，循环重新进入步骤或人工重放使用不同键。外部服务必须使用实际传入的 key 作为幂等键和回调键。自定义 Async.EventKey 与手工 workflow.Wait 的调用方负责轮次隔离。

## Redis 已完成任务保留策略

`store.PurgeCompleted(ctx, cutoff, limit)` 按完成时间删除最多 1000 个任务及对应结果与回调 inbox；不会删除 active/failed 任务。回调按 job 分 Hash，完成索引按时间排序，避免全库扫描。需要定时回收时显式注册 `store.RunRetention(ctx, 7*24*time.Hour, time.Minute, 500)`（业务需处理返回错误）；默认不删除历史结果。开启后必须使用永不复用的全局唯一 job ID，例如 UUID，并确保结果查询和回调重试所需的保留窗口不超过 retention。v3 使用新命名空间，不迁移此前开发版本数据。

## 批量提交

在 Performance 选择合批且 Store 支持 `queue.BatchApplier` 时，Worker 对成功 transition 启用合批（默认最多 16 个、不超过 Concurrency，等待 500 微秒）。普通用户选择 Latency 即可禁用。高级兼容选项 `ApplyBatch: 1` 同样禁用。Redis 使用 EvalSha pipeline，每个 Lua transition 独立原子、独立 fence 校验及结果；不是整批事务。NOSCRIPT 单独回退脚本加载；其他不确定写入由 lease 恢复。SQL 支持无 Effect 的 Next/Complete 共享有界事务；显式 BatchEffect / GroupedEffect 也可共享事务及回滚。普通非 opt-in Effect、Wait、Outbox 仍独立 Apply。动态子任务使用 Join 感知终态提交。共享资源执行等待提交时释放 CPU scope，仍占用 live permit。

## 空闲自适应轮询

Worker 默认从 2ms（或更短的 Poll）开始空闲轮询，连续空领取指数退避至 Poll（默认 100ms）；成功领取时恢复 PollMin。没有 Notifier 时，本地任务提交完成会立即唤醒空闲等待。可通过 PollMin 和 Poll 调节延迟与空转开销，设置相同值恢复固定轮询。仍以 Concurrency、ClaimBatch 和共享 live permit 为领取上限；这不是动态扩容或入口限流。

## 阶梯负载测试

设置 STEPHARBOR_LOAD_TEST=1 与 STEPHARBOR_REDIS_TEST_ADDR，运行 `go test -v -count=1 -run '^TestRedisWorkflowLoad$' ./src/queue/redis`。测试通过真实 Worker、Redis、MessagePack/Zstd 和三个 ReplaySafe 步骤执行 100/500/1000/2000/5000 jobs/s 的 3 秒独立负载。生产端每 10ms 批量提交，最多 4096 未确认任务，显式统计背压拒绝与错过的计划提交；按成功 Apply 应答计算完成数与延迟。常规 CI 自动运行 100/5000 jobs/s 端点；完整阶梯与业务 profiles 使用手动 Performance workflow。GOMEMLIMIT=1GiB 是 Go GC 软目标，并非进程 RSS 硬限制；结果为合成任务吞吐，不代表 HTTP 或外部模型性能。

## SQL fast paths and batch semantics

SQL Claim locks eligible rows and updates up to 100 fenced rows per SQL
statement inside the same transaction. SQL Next/Complete without outbox uses
a conditional UPDATE as the row lock and fence check, avoiding a redundant
SELECT; the result and any application effect remain atomic with the state.
Worker ApplyBatch coalesces independent, effect-free Next/Complete transitions
into bounded transactions (up to 32 items); results use bulk INSERT. Wait,
application effects and outbox transitions retain their existing isolated
transaction. Stale fences and invalid items are reported independently. A SQL
statement or commit error may affect the whole shared transaction; every
unacknowledged item is returned as an error, not retried blindly.
Select Performance: worker.Latency to disable coalescing; the legacy ApplyBatch=1 override remains supported.

## Durable local continuation

On SQL stores without outbox, a worker may commit a Next checkpoint and
immediately execute it under the same live permit, eliminating the subsequent
Claim round trip. Each checkpoint remains durable; any Effect is still
committed atomically. A new fence invalidates stale workers, attempt resets
for the next step, and generation increases once. The default local execution
window is four steps; set MaxLocalSteps=1 to disable. Wait, Complete, retries,
foreign worker kinds and the end of a window use the ordinary queue path.
Outbox-enabled stores and adapters without ContinuationStore retain their
existing dispatch behavior. This is distinct from replay-safe Step Fusion:
local continuation keeps every checkpoint and does not replay completed effects.

## Shared lease manager

Each Worker.Run now uses one shared renewal ticker and a registry of active
leases instead of a goroutine and ticker per step. Short steps never issue a
renewal; due renewals use at most eight concurrent RPCs. Registration covers
handler and persistence. Errors cancel only the affected lease; entries are
lease-specific so an older renewal cannot cancel a local continuation. This
reduces goroutine/timer overhead. Slow renewal I/O and very large live
windows need further load validation.

## Batch lease renewal and local commit hints

The shared manager uses BatchRenewer when provided. All SQL backends use the
same bounded transaction of up to 64 individually fenced UPDATE statements;
no dialect-specific RETURNING is used. Stores without BatchRenewer retain
bounded concurrent individual renewals. Stale fences are isolated; a failed
transaction reports errors for all unacknowledged items.

For a single-process SQL application, configure `gormqueue.Store{DB: db,
Wakeup: &queue.Wakeup{}}` and share that Store (or the same Wakeup pointer)
with producers and workers. Successful Transact/Apply/ApplyBatch commits
broadcast a local hint. Workers subscribe before Claim and wake on the hint
when idle, with adaptive polling retained for deadlines, external writers,
missed hints and future-ready jobs. If an explicit distributed Notifier is
configured it takes precedence. Local hints are not a durable message bus;
external transactions not using Store.Transact must notify after commit or
rely on polling. Wakeup is opt-in; no global registry or goroutine is added.

## SQL portability contract

The SQL queue adapter uses one shared implementation for SQLite, PostgreSQL
and MySQL. Do not branch on the database dialect to implement Claim, Apply,
Advance or Renew. Use parameterized common SQL expressions, transactions,
conditional updates and GORM's portable lock abstraction. Driver-specific
SQL rendering is handled by GORM (SQLite does not provide row-level locks).
No database-specific CTE/RETURNING optimization or mandatory extension is
required. Database-native diagnostics in tests are allowed only for measuring
server behavior, not for implementing queue semantics. Every SQL optimization
must pass the same integration and business scenario tests on all three
backends.

## Portable batch submission

Use Plan.EnqueueBatch with []workflow.Submission[S] in Store.Transact. Return
any error from the transaction callback. SQL emits up to 32 jobs per INSERT
and batches outbox rows in the same transaction. Other stores fall back to
Enqueue; Redis already stages multiple writes in Transact. Duplicate IDs
or later chunk failures roll back the SQL transaction. No dialect branch or
specific SQL extension is required. The Activity Task scenario uses this API.

## Await workflow results

Plan.AwaitResult(ctx, store, jobID, 0) uses a targeted in-process completion
hint when the store has a shared queue.Wakeup and falls back to 500ms polling.
It subscribes before reading the durable result, releases the subscription
on every exit, retries only ErrResultPending, and never trusts hints as
results. SQL and Redis implement the same API. Failed/missing jobs with no
result wait until context cancellation; always provide a bounded context.
Other adapters must wrap their not-ready result error in queue.ErrResultPending
for polling; genuine DB and decoding failures are returned immediately.
Agent Harness and Voice Room scenario tests exercise this path.

## Unchanged checkpoints

ContinueUnchanged, GoToUnchanged and WaitUnchanged explicitly declare that
state is identical to the current step input (including nested references).
Only use these helpers for truly read-only state transitions. The runtime
reuses encoded bytes only if every step in a fused execution window preserves
state. SQL and Redis omit checkpoint writes for such Next/Wait transitions;
legacy adapters can still use Transition.Payload. A pending callback re-wait
also preserves the original checkpoint. Fence, generation and lease updates
remain durable. This does not implement arbitrary state deltas or alter the
schema. BenchmarkUnchangedCheckpoint compares a 64 KiB pseudo-random state.

## Typed state within durable continuation

Spec.ReuseLocalState is opt-in. A private handler per claimed execution
window retains a single decoded successor state, consumed only after the
worker acknowledges Advance and the next job's ID, kind, version, generation,
replay, attempt and encoded bytes match. The durable checkpoint is still
serialized and committed before the next step. Effects and asynchronous
boundaries discard the candidate; retries and new claims decode storage.
Only opt in if state round-trips without semantic loss under the configured
codec, including custom serialization, ignored fields, pointer aliasing and
map/slice semantics. Handlers must not retain mutable references or modify
returned state asynchronously. Default behavior remains decode-on-step.
The activity example opts in with a value-only state and unchanged check.

## Portable multi-row Apply

Independent Next/Complete transitions without effects or outbox share one
transaction. Consecutive primary-key-ordered rows of the same update shape
use one multi-row conditional UPDATE, with ordinary CASE expressions for
per-job next kind and changed payload. KeepPayload groups omit payload writes.
Large payload groups are bounded to a 1 MiB budget (individual larger payloads
use the existing single-row path). Every UPDATE includes state, lease expiry,
and individual fence checks. A mismatch in affected row count aborts the
speculative transaction and falls back to individually fenced updates;
no successful result is published before commit. Infrastructure/commit
errors are returned without speculative replay. Wait, non-opt-in effect and outbox transitions retain isolated Apply;
explicit grouped effects and join-aware completion share the fenced core. The implementation is shared by all
SQL backends; no RETURNING or dialect-specific branching is required.

## Metadata-only control operations

Callback delivery locks only job identity, state, wait and dispatch fields;
callback/result reads project only their payload. Replay without outbox is a
single conditional UPDATE; with outbox it locks only replay/dispatch metadata.
Claim still loads the durable checkpoint needed for execution in the same
query. Outbox Claim updates bounded groups of up to 100 fenced rows instead
of one statement per row. All use the same portable SQL adapter. No physical
schema migration or extra query on the ordinary Claim path is required.
BenchmarkLargeCheckpointProjection compares whole-row and metadata-only reads
for a 1 MiB SQLite checkpoint, not production workflow throughput. Physical
checkpoint separation remains a separate design decision: measure the benefit
against extra reads, transactional writes and migration costs first.

## Bounded persistence I/O and adaptive batching

When Resources is configured, worker Claim and actual Apply/Advance/Retry/Fail
or ApplyBatch calls use the shared DatabaseSlots limit. A batch submitter
parks CPU but does not acquire the database lane while waiting for collection;
only the dispatcher acquires one permit for the actual batch. Explicit business
Scope.Database calls share the same lane. Renewal and outbox maintenance keep
their existing independent scheduling to avoid delaying lease safety behind
ordinary work; this is not a global database connection limit. Effects must
use the provided transaction rather than recursively acquiring the lane.
Set DatabaseSlots explicitly for workloads previously relying on unbounded
worker persistence concurrency (default is one). AdaptiveApply is opt-in:
isolated submissions after idle flush immediately, queued items are drained
first, and the delay shrinks for singleton batches and grows for filled batches
between min(25us, ApplyDelay) and ApplyDelay. Hard concurrency, batch size,
and timeout limits do not change. This is not dynamic live-slot resizing.

## Persistence v2

BatchAdvancer shares the bounded worker persistence dispatcher; the SQL
adapter commits independent Next transitions using fenced multi-row UPDATEs
and returns successor leases only after acknowledged commit. DisableBatchAdvance
restores individual continuation writes. Mixed Apply/Advance groups retain
queue order. BatchEffect (workflow.GoToWithBatchEffect and
CompleteWithBatchEffect) explicitly opts independent database-only effects
into shared transactions. Effect failure may roll back unrelated eligible
jobs in that chunk; use ordinary Effect when independent rollback or ordering
is required. Stale-fence fallback occurs before effects. Advance fallback
commits each valid lease independently. The activity award example opts in
because its unique-key insert is independent and idempotent.

Fixed parameterized SQL on single-row Apply/Advance/Renew bypasses GORM's
model update builder while retaining dialect quoting, placeholders and native
transaction handles. No backend-specific SQL branch is added. The optional
ReadyProbe uses a metadata-only non-locking SELECT after empty Claim; it skips
empty transactions but positive hints still require ordinary fenced Claim.
Local wakeups bypass probing; polling remains bounded. Redis RenewBatch uses
64-command EVALSHA pipelines with definite NOSCRIPT fallback only. Actual
performance must be verified by CI and repeated profiles.

## Persistence grouping and direct SQL execution

The dispatcher stably groups independent Apply and Advance submissions in a
bounded collection instead of splitting interleaved operations into singleton
runs. Duplicate job IDs, Wait, and non-opt-in effects prevent reordering.
ObservePersistence reports actual adapter dispatch size/capacity, operation
and duration (not the count of database statements inside that dispatch).
The callback must be non-blocking and safe across worker instances.

Construct a typed group once with queue.NewEffectGroup(func(tx, []T) error),
then use workflow.GoToWithGroupedEffect or CompleteWithGroupedEffect. The SQL
adapter invokes matching adjacent effect groups once, after all valid job
fences and result writes. Stale items are excluded. Effects execute within the
same transaction; failure rolls back the chunk. A singleton or a store without
grouping executes the same function with one item. Groups must be independent,
immutable database-only writes. The activity award example issues one
multi-row idempotent INSERT per group rather than one INSERT per job.

Private fixed Apply/Advance/Renew updates, multi-row fenced updates and direct
result inserts now use the active GORM connection/transaction's ExecContext
with GORM's dialect binder and quoting. The logger and ParamsFilter remain
active; model/Raw callbacks are deliberately bypassed for these private queue
statements. No backend-specific SQL logic or schema change. Other operations
and user effects retain their existing GORM paths. A cumulative Transaction
profile includes driver/database I/O and descendants, so a high percentage
alone is not evidence that ORM reflection is the bottleneck.

### Optional persistence scheduling policies

PersistenceShards=2 permits two concurrent batch dispatchers, using stable
job-ID routing; the existing database lane remains the hard concurrency bound
when Resources is supplied. Sharding can fragment batches and is opt-in.
AdaptiveAdvance bypasses the batch queue for an effect-free continuation when
no other successful handler is persisting, without bypassing the database lane.
DisableBatchAdvance and DisableBatchEffects permit direct, isolated commits.
All policies are opt-in; unchanged defaults preserve previous behavior.
ObservePersistence now reports direct commits separately and mean per-item
queue residence for batch dispatches, including database-permit wait. The
callback must be concurrency-safe and non-blocking.

### Measured direct-first defaults

Same-runner A/B showed direct commits leading three PostgreSQL/MySQL business
scenarios; the agent loop and Redis load retain advantages from batching.
Worker Performance now defaults to Auto: a continuation-capable store
uses direct commits; eligible non-continuation stores also start direct in Auto.
Explicit legacy tuning retains its configured behavior. Latency and Throughput select
the paths explicitly. The agent example opts into Throughput;
other SQL examples use direct-first Auto. This is a capability/workload policy,
not a database dialect branch. Do not automatically switch shared-effect
rollback semantics at runtime. Shards and adaptive Advance remain opt-in.
Native fixed SQL remains unchanged because A/B results were mixed; the full
manual A/B retains a GORM Exec diagnostic variant.

### Adaptive persistence controller (Auto)

Auto without explicit advanced tuning uses two bounded, per-worker-run
controllers for effect-free Apply and Advance. All eligible Auto workers start direct, including Redis. Legacy/fixed modes keep their configured starting path. Explicit Latency, Throughput,
legacy tuning, single-concurrency and outbox workers do not explore. Wait,
Effect (including opt-in grouped effects), Retry, Fail and Renew are not
experimented on. Auto uses isolated Apply/Advance for Wait and Effect.
Throughput still permits explicitly authorized shared-effect batching.

Each controller observes successful acknowledged completions, elapsed
persistence time including queue/resource wait, bounded histogram tail
estimates, and concurrent submission pressure (overlap observed at admission or completion). It requires windows of at
least 128 completions and one second, with at least half seeing competing
persistence calls, and three qualifying windows before probing. The baseline
uses EWMA 0.2. Three qualifying probe windows with >~15% completion-rate
gain and bounded p95/p99 are needed to accept batching; direct can also win
with comparable throughput and substantially lower p95. Failed probes,
sparse load and batch write errors stop the experiment; five-second cooldown
prevents oscillation. Probes expire after ten seconds even without enough
completions; the next admission or completion returns to the prior policy.
Only future submissions change route, never replay an
ambiguous write. Old in-flight samples are discarded by policy epoch.
Batch collection also uses bounded adaptive delay. This first implementation
uses observed completion rate as a proxy under concurrent demand, not a
proof of comparable external offered load or globally optimal throughput.
Tail estimates are bucketed, not exact. No automatic dispatcher scaling,
SQL dialect branches, new configuration options or long automatic A/B job.

Renew and RenewBatch handle zero changed rows due to timestamp precision
by checking the same live fence on that connection/transaction, rather than
misreporting a valid unchanged renewal as lease loss.


### Auto batch capacity and delay

Auto owns a dispatcher-local collection policy in addition to the two route
controllers. It starts at min(4, maximum), stays between min(2, maximum) and
min(16, Concurrency), and evaluates eight actual collections per window.
Sustained homogeneous full batches grow by one; sparse collections, observed
errors or disproportionate service/acknowledgement cost shrink capacity by
half. Two windows of cooldown follow a decrease. Collection delay starts at
up to 100us, shortens for full/idle/sparse or regressing batches, and may
increase in moderate-fill windows only if cost and latency are not worsening
(maximum remains ApplyDelay). The reported Capacity is now the actual
collection limit for that dispatch. Mixed Apply/Advance groups cannot count
as a full homogeneous batch. The route controller continues to judge the
resulting end-to-end completion rate and estimated tail latency.

No new public settings; explicit profiles/legacy tuning retain their existing
fixed limits and delay behavior. This is a bounded heuristic, not a proven
optimal capacity search. Both operation types share one dispatcher capacity
policy; adapter chunk limits, Claim/Renew batching and DB concurrency are
unchanged. No already-admitted writes are replayed on a capacity change.

### Sustained-load controller refinement

All eligible Auto workers start direct. Sixteen consecutive non-overlapping
completions or a long idle gap restore direct without waiting for 128 samples.
Rejected probes back off 15/30/60 seconds; a genuine sparse regime clears
stale evidence. A Batch route probe uses the configured bounded full capacity
and coalescing delay for a stable comparison, rather than testing a moving
2–4-item candidate. Once accepted, dispatcher capacity tuning resumes from
the tested limit. Fixed profiles are unchanged. No dialect-specific policy,
new public knob, or repeat execution is introduced. This improves the search
procedure, not a guarantee of 95% throughput; long-run tests must verify it.

## 动态编排与多轮搜索 / Dynamic orchestration and search

SQL 使用事务 SpawnEffect，Redis 使用结构化 Outcome.Spawn。父 Worker 走基础 Store，子任务 Kind 使用 Join 感知 ChildStore。Search 复用 durable Next 与 WaitAll。使用 Decision 读取提前决策，Results 读取完整终态；超时不自动取消。详见 [Search](src/search/README.md)、[架构](ARCHITECTURE.md) 与 [科研示例](examples/scientific-discovery/README.md)。

SQL uses transactional SpawnEffect; Redis uses structured Outcome.Spawn. Child workers must use dedicated join-aware stores. Search bounds issued candidates, not provider expenditure. Budget, Executor and Artifact lifetimes remain explicit.
