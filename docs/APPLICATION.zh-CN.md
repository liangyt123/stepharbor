# 应用 API

[English](APPLICATION.md) · [首页](../README.zh-CN.md)

根包 `stepharbor` 负责应用装配，并非第二套执行引擎。它创建普通 Workflow Worker，共享现有 Engine 的资源协调器。

## 生命周期

1. `Open(ctx, Config{Storage: SQLite(path), Workers: 4})` 初始化存储，此上下文限定初始化过程。
2. 启动前使用 BindTask、Bind、BindSearch 或 BindTree 注册全部计划。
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

`handle.Cancel(ctx, logicalID, reason)` 仅支持 BindTask 的独立单步任务。原子撤销租约围栏、写入取消终态；重复取消不覆盖第一次原因。已经完成或失败的任务不能取消。取消不回滚已经发生的外部副作用，也不保证立即停止正在运行的函数。取消任务不能通过 Retry 恢复。复杂流程与递归树使用已有组取消接口；尚未提供跨树级联取消与恢复；参见[任务树生命周期设计](TREE-LIFECYCLE.zh-CN.md)。

## 递归工作流

`BindTree(app, plans)` 接收一个使用应用 JoinReader 构建根计划和递归子计划的函数。根与子计划名称必须不同；子 Worker 使用 Join-aware 存储，允许子计划递归派生自身。Search 与 Tree 共享注册路径。业务负责深度、预算、终止条件及外部副作用幂等。

参见[深度研究](../examples/deep-research/README.zh-CN.md)。

## 顺序工作流

对于固定顺序的状态转换，可以直接构建普通 Plan，无需手动声明步骤图：

```go
plan, err := workflow.Linear("order", "1", func(s Order) Order { return s },
    workflow.LinearStep[Order]{Name: "validate", Run: validate},
    workflow.LinearStep[Order]{Name: "prepare", Run: prepare},
)
handle, err := stepharbor.Bind(app, plan)
```

其中 validate 和 prepare 的签名均为 `func(context.Context, Order) (Order, error)`。片段省略错误检查；绑定后调用 Start，再通过句柄提交任务。Linear 仅将顺序步骤转换为原有 Spec，不自动推断可安全重放的内联步骤。分支、回调和事务效果仍使用 Spec。步骤可能在故障后重放，业务处理必须满足相应幂等要求。

运行[完整示例](../examples/quickstart/pipeline/main.go)：

```sh
go run ./examples/quickstart/pipeline
```

## 存储与边界

- SQLite(path)：应用拥有本地文件连接；需要 CGO 和 C 编译器。
- SQL(gormqueue.Store, prefix)：借用 GORM 连接，使用稳定、独立的汇聚表前缀；支持 SQLite、PostgreSQL、MySQL。
- Redis(redisqueue.Store)：借用单实例 Redis 客户端及稳定前缀，需配置持久化和 noeviction。

SQL 统一初始化队列表与汇聚表。Close 不关闭借入连接。Config.Performance 直接使用 Worker 的 Auto、Latency、Throughput 偏好，默认 Auto。Outbox 与更底层的高级调优仍使用 Engine 和适配器。

Workers 默认每个普通计划或子计划四个 Worker，并为每个 Search 或 Tree 增加一个父协调 Worker，并非全局并发限制；Resources 控制共享资源许可。BindSearch 自动注册 Join-aware 子 Worker，当前版本不要将同一子计划重复注册到其他流程。Search 限制与终止状态仍由业务策略处理。

## 示例

- [自动化测试](../examples/automated-testing/README.zh-CN.md)：通过应用接口绑定测试矩阵。
- [新闻分析](../examples/market-intelligence/README.zh-CN.md)：通过应用接口绑定迭代搜索。

- [多智能体](../examples/multi-agent/README.zh-CN.md)：共享审核策略，通过 BindSearch 注册和执行。
- [自动优化](../examples/auto-optimizer/README.zh-CN.md)：外层采用应用 API，内层实测保留独立 Worker 性能配置。
- [科学发现](../examples/scientific-discovery/README.zh-CN.md)：借用 SQL 连接，保留业务预算与独立执行账本。

- [深度研究](../examples/deep-research/README.zh-CN.md)：BindTree 自动注册递归计划。
- [模型训练](../examples/model-training/README.zh-CN.md)：批量提交、Signal 与显式资源准入。
- [流式处理](../examples/streaming-etl/README.zh-CN.md)：有界窗口原子提交与 Operation 批处理。

独立性能测量、原生事务和高级控制仍可直接使用底层接口。

现有底层接口继续保留。
