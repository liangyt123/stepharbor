# 应用 API

[English](APPLICATION.md) · [首页](../README.zh-CN.md)

根包 `stepharbor` 负责应用装配，并非第二套执行引擎。它创建普通 Workflow Worker，共享现有 Engine 的资源协调器。

新建独立 Go 工程请先阅读[团队接入指南](CONSUMER.zh-CN.md)。以下 API 片段使用 `preset`（`github.com/liangyt123/stepharbor/plugins/storage/preset`）；需要持久工作流 Codec 时使用 `recordcodec`（`github.com/liangyt123/stepharbor/plugins/codec/record`）。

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

## 生命周期

1. `Open(ctx, preset.SQLite(path, preset.WithWorkers(4)))` 初始化存储，此上下文限定初始化过程。
2. 启动前使用 BindTask、Bind、BindSearch、BindTree、BindDAG 或 FanOut 注册全部计划。
3. Start(lifetimeCtx) 启动 Worker；上下文控制整个应用运行周期。
4. 使用类型化句柄提交任务并等待持久结果。
5. Close() 停止 Worker，等待进行中的句柄调用，再关闭自有存储；启动失败也应调用。不要在 Worker 处理函数或错误回调中调用 Close。

运行[最小程序](../examples/quickstart/task/main.go)：

```sh
go run ./examples/quickstart/task
```

## 类型化句柄

| 注册函数 | 输入 | 返回结果 |
|---|---|---|
| BindTask | 类型化函数的输入 | 函数结果 |
| Bind | 已有 Workflow 的状态 | Plan 结果 |
| BindSearch | 领域搜索状态、策略与子计划 | 完整 search.State（含终止状态） |
| BindTree | 使用应用汇聚后端构建根计划与递归子计划 | 根计划结果 |
| BindDAG | 类型化节点、依赖与子计划 | GraphHandle，dag.Result（节点状态及成功结果） |
| FanOut | 单轮分片策略、子计划与汇聚函数 | FanOutResult（含完成、超时及数量） |

Submit 持久提交初始检查点，Await 读取持久结果，Run 依次执行二者。二者并非同一事务。重复 ID 由存储拒绝；提交结果不确定时，应对账或等待原 ID，而不是随意换 ID。Handle.JobID 返回由流程名、版本及逻辑 ID 确定的稳定物理 ID。兼容检查点应保持版本稳定。此入口生成的 ID 不会自动定位旧接口直接提交的原始 ID。

Status 返回持久任务的元数据（状态、最近错误、尝试次数与重放次数）。Await 与底层 Plan.AwaitResult 共享终态处理：SQL 与 Redis 直接返回 queue.ErrJobNotFound、queue.ErrJobFailed、queue.ErrJobCancelled 或 queue.ErrResultUnavailable；只有仍在执行的任务继续等待。已完成结果的正常读取路径不额外查询任务状态。第三方仅实现 ResultReader 的适配器没有终态检查能力。

Retry 仅支持 BindTask 创建的单步任务，使用现有失败重放机制。失败终态才能重放，保留原输入及逻辑 ID。复杂工作流与 Search 返回 ErrReplayUnsupported，避免破坏派生任务的不可变收据与恢复协议。重放请求需由操作者串行化，响应不确定时应先查询状态。取消等待不等同取消持久任务；派生任务组取消仍使用 orchestration 的已有接口。任务可能重放，外部副作用须幂等。

## 批量提交、回调与取消

```go
err := handle.SubmitBatch(ctx, []stepharbor.Submission[Order]{
    {ID: "order-001", Input: first},
    {ID: "order-002", Input: second},
})
```

每批 1 至 128 项，先验证 ID 与编码输入，再在一个事务中提交；存在重复 ID 或存储错误则整批失败。SQL 使用多行插入，Redis 使用已有事务暂存与原子提交。单批上限限制任务数量，不限制任意单个输入的字节数。

`handle.Signal(ctx, logicalID, callbackKey, payload)` 向原有持久收件箱递交回调。使用执行计划签发的真实 key；相同 key 与相同内容可重复递交，冲突与过期遵循底层存储契约。禁止外部发送 join: 内部通知。认证与外部回调来源校验仍由业务负责。

`Handle.Cancel(ctx, logicalID, reason)` 撤销独立任务的租约围栏，并对复杂流程保留的后代任务组执行级联取消。持久化取消意图在中断后由应用恢复服务继续执行。重复取消保留首次原因；已完成根任务不可取消，失败的复杂根任务保留失败状态并取消后代。取消不回滚外部副作用，也不保证立即中断运行中的函数。取消后的任务不可重放；重新执行请使用新的逻辑 ID。

## 递归工作流

`BindTree(app, plans)` 接收一个使用应用 JoinReader 构建根计划和递归子计划的函数。根与子计划名称必须不同；子 Worker 使用 Join-aware 存储，允许子计划递归派生自身。Search 与 Tree 共享注册路径。业务负责深度、预算、终止条件及外部副作用幂等。

参见[深度研究](../examples/deep-research/README.zh-CN.md)。

## 顺序工作流

对于固定顺序的状态转换，可以直接构建普通 Plan，无需手动声明步骤图：

```go
plan, err := workflow.Flow(recordcodec.RecordOptions{}, "order", "1", func(s Order) Order { return s },
    workflow.Transform("validate", validate),
    workflow.Transform("prepare", prepare),
)
handle, err := stepharbor.Bind(app, plan)
```

其中 validate 和 prepare 的签名均为 `func(context.Context, Order) (Order, error)`。绑定后调用 `Start`，再通过句柄提交任务。`Flow` 默认按声明顺序推进。`Transform` 处理状态转换，`Do` 处理显式结果及事务效果，`Await` 处理回调。各阶段有独立的持久化边界，可用 `Compute` 显式允许安全重放和内联。处理函数需要满足相应幂等要求。

在步骤上用 `To("approve", "reject")` 声明分支，由 `Do` 的处理函数或 `Await` 的回调返回 `workflow.GoTo` 来选择目标。后面还有其他步骤声明时，可以用 `To()` 明确当前步骤没有后继。返回 `workflow.Complete` 会在当前步骤完成整个流程。参见[分支入门示例](../examples/quickstart/main.go)。

HTTP 或 CLI 回调校验来源后，将逻辑任务 ID、框架签发的 key 和事件内容交给 `handle.Signal`。原步骤会从持久等待状态恢复。[重启测试](../restart_contract_test.go) 覆盖了批准和拒绝两条路径。

运行[完整示例](../examples/quickstart/pipeline/main.go)：

```sh
go run ./examples/quickstart/pipeline
```

## 存储与边界

需要隔离依赖时，在 `stepharbor.Config` 中直接选择 `memory.Storage()`、`sqlite.Storage(path)`、`sqljoin.Storage(gormqueue.Store, prefix)`（plugins/storage/orchestration）或 `redisqueue.Storage(redisqueue.Store)`（plugins/storage/redis），并配置 `record.RecordOptions{}`。下方综合 preset 会引入全部后端工厂。详见[存储插件](../plugins/storage/README.md)。

- preset.Memory()：应用自有、进程内原生事务存储；不跨 Open 或进程保留状态。
- preset.SQLite(path)：应用拥有本地文件连接；需要 CGO 和 C 编译器。
- preset.SQL(gormqueue.Store, prefix)：借用 GORM 连接，使用稳定、独立的汇聚表前缀；支持 SQLite、PostgreSQL、MySQL。
- preset.Redis(redisqueue.Store)：借用单实例 Redis 客户端及稳定前缀，需配置持久化和 noeviction。

SQL 统一初始化队列表与汇聚表。Close 不关闭借入连接。Config.Performance 直接使用 Worker 的 Auto、Latency、Throughput 偏好，默认 Auto。使用 ConfigureWorker 按计划调整执行策略；原生事务与适配器专属集成仍可使用 Engine 和底层接口。

Workers 默认每个普通计划或子计划四个 Worker，并为每个 Search 或 Tree 增加一个父协调 Worker，并非全局并发限制；Resources 控制共享资源许可。BindSearch 自动注册 Join-aware 子 Worker，当前版本不要将同一子计划重复注册到其他流程。Search 限制与终止状态仍由业务策略处理。

## 示例

- [群聊](../examples/group-chat/README.zh-CN.md)：有界分片派生、SQL 批量事务与共享历史。

- [支付工作流](../examples/payment/README.zh-CN.md)：持久回调、SQL 收据事务与对账。

- [自动化测试](../examples/automated-testing/README.zh-CN.md)：通过应用接口绑定测试矩阵。
- [新闻分析](../examples/market-intelligence/README.zh-CN.md)：通过应用接口绑定迭代搜索。

- [多智能体](../examples/multi-agent/README.zh-CN.md)：共享审核策略，通过 RunSearch 执行。
- [自动优化](../examples/auto-optimizer/README.zh-CN.md)：外层采用应用 API，内层实测保留独立 Worker 性能配置。
- [科学发现](../examples/scientific-discovery/README.zh-CN.md)：借用 SQL 连接，保留业务预算与独立执行账本。

- [深度研究](../examples/deep-research/README.zh-CN.md)：HTTP 使用 DAG；递归 RunTree 保留为回归场景。
- [模型训练](../examples/model-training/README.zh-CN.md)：批量提交、Signal 与显式资源准入。
- [流式处理](../examples/streaming-etl/README.zh-CN.md)：有界窗口原子提交与 Operation 批处理。

独立性能测量、原生事务和高级控制仍可直接使用底层接口。

普通业务优先使用根包应用 API；底层接口用于自定义适配器、原生事务和受控性能实验。

## 单次执行与单轮分发

独立程序可通过 `RunTask(ctx, cfg, name, version, id, input, fn)` 执行单个持久化任务，自动关闭应用。长期运行的服务继续显式 Open、Bind、Start、Close；不要为每个请求重新创建应用。WithApp 管理作用域内的关闭并保留关闭错误，回调内仍需先绑定再启动。

`FanOut(app, name, version, maxItems, timeout, split, child, collect)` 表达一次有界并行分发。split 产生子任务输入，collect 按原顺序接收成功结果；空分片、超限、失败或取消的子任务阻止汇聚。复用原有 Search 的持久化派生与汇聚实现，成功时直接完成，不额外推进轮次检查点。FanOutResult.TimedOut 表示超时，并不意味着外部副作用已停止。见 [群聊](../examples/group-chat/README.zh-CN.md)。

在 Memory、PostgreSQL 和 Redis 上，FanOut 和 `BindSearch` 的每轮子计划如果只有一个可安全重放的同步步骤并启用内联，例如 `workflow.Compute`，可以共用一份批次租约。配置了子任务执行钩子或包含独立持久步骤的计划使用逐子任务租约。父任务统一按输入顺序读取汇聚收据。Memory 对包含多个成员的组使用批次租约，并把检查点保留在进程内 Store。对逐子任务租约，Auto 模式下可以合并重叠的完成写入，立即提交已收集的结果。

### 单次执行入口

| 函数 | 执行范围 |
|---|---|
| RunTask(ctx, cfg, name, version, id, input, fn) | 一个持久函数 |
| RunFlow(ctx, cfg, plan, id, input) | 一个已验证的 Plan |
| RunSearch(ctx, cfg, name, version, limits, strategy, child, id, input) | 有界迭代搜索 |
| RunTree(ctx, cfg, build, id, input) | 递归任务树 |

四个入口共享作用域生命周期，关闭错误会与执行错误合并。持久化任务身份由计划名称、版本和逻辑 ID 决定；重复 ID 不会自动重跑。长期服务复用 Handle，不要每个请求创建应用。

## 扩展契约

全局 `Config.Middleware` 在工作流专属中间件外层执行；`ConfigureWorker` 按 WorkerInfo 的角色和身份调整执行策略。中间件必须保持任务身份与持久化边界，不能自行重放已执行的外部副作用。观察器记录的是执行尝试，不是已提交事务。Limit 超限返回临时错误，可能耗尽重试预算。

`App.Use`（配合 `WithComponent` 或 `WithDrain`） 在启动前注册生命周期组件。组件应响应上下文取消；启动失败时，已打开的组件逆序释放。不得在组件回调中同步关闭自身所在 App。

`CustomStorage` 接收已初始化的 StorageAdapter。Base、Child、Join、Tree 必须共享同一事务域，保证租约围栏、原子派生、事件及收据一致性。可选 Close 表示资源所有权转交给 App。接口满足不等于一致性认证；第三方实现需另行验证故障恢复和事务语义。

`recovery.Permanent(err)` 保留原始错误并禁止自动重试。CPU、网络、数据库及 Live Permit 仍由统一调度器管理。

日常 PR 执行快速 CI；添加 full-ci 标签或手动运行 CI 进行完整验收；Performance 单独手动执行。发布前检查对应提交的完整测试、Race、性能结果与文档一致性。

完整扩展代码与测试契约见 [扩展开发指南](EXTENSIONS.zh-CN.md)。

## 动态依赖图

先 Open，绑定全部计划后 Start，使用结束后 Close。以下片段导入 context、stepharbor、github.com/liangyt123/stepharbor/src/dag 和 github.com/liangyt123/stepharbor/src/workflow；app 已初始化，ctx 有调用截止时间。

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

Submit / Run 创建封闭图；Create / Append / Seal 支持有界追加。Snapshot 读取图状态；Await 仅观察结果，不参与调度。Done 表示全部节点终态，不代表全部成功。Cancel 撤销已准入任务租约并取消待执行节点。Await 超时不取消图。重启使用相同绑定名、版本与逻辑 ID。

在 Memory、PostgreSQL 和 Redis 上，如果提交时图已封闭，且节点计划只有一个可安全重放的同步步骤并启用内联，系统会为整张图使用一份租约。Worker 在图内复用父节点结果，分批写入检查点。可追加的图、设置了节点执行钩子的图和包含独立持久步骤的图使用逐节点租约。

GraphHandle.Submit(ctx, id, nodes, gormqueue.Write(write)) 将 SQL 领域记录和封闭图原子提交。Redis 在执行回调前拒绝该 SQL 专用接口。其中 `gormqueue` 为 `github.com/liangyt123/stepharbor/plugins/storage/gorm` 的导入别名，`write` 类型为 `func(*gorm.DB) error`。详见 [DAG 边界](../src/dag/README.zh-CN.md)。
