# 持久化设计

[English](PERSISTENCE.md)

[架构](../ARCHITECTURE.zh-CN.md) · [使用指南](../GUIDE.zh-CN.md)

本文说明统一队列与 Worker 的实现契约。早期独立事务的描述仅针对普通非显式合批 Effect；分组 Effect 和动态子任务终态共享 Fence 提交核心。最新控制器策略覆盖早期冷却参数。

## SQL 可移植性与快速路径

SQLite、PostgreSQL、MySQL 共用队列契约与可移植的事务路径。PostgreSQL 用一条语句完成 `SKIP LOCKED` 选取、租约更新和检查点返回，也用一条带围栏检查的语句原子提交普通终态和结果。两条路径使用内置 CTE 和 `RETURNING`。SQLite 和 MySQL 使用可移植路径，领取顺序、旧租约拒绝、结果原子性和提交后通知遵循同一契约。

Claim 锁定候选后每条 SQL 最多更新 100 行。无 Outbox 的 Next/Complete 使用条件 UPDATE 同时获取锁并检查 Fence，省去重复 SELECT。结果与业务 Effect 同事务提交。无 Effect 的普通 Next/Complete 可以共享事务，每个 SQL 分块最多 32 项及 1 MiB 数据；同形状更新使用 CASE 表达式，KeepPayload 省略状态写入。超限单项使用独立路径。状态、租约期限、Fence 必须全部满足；影响行数不符在明确回滚后逐项隔离旧租约，未知提交结果不盲目重放。普通 Effect、Wait、Outbox 独立执行；显式分组及 Join 终态走共享核心。

固定 SQL 通过活动 GORM 连接或事务的 ExecContext 执行，保留方言引号、占位符、logger 和 ParamsFilter，跳过私有语句的模型回调。业务 Effect 仍走原 GORM 路径。累计 Transaction profile 包括数据库 I/O，不足以证明反射开销是瓶颈。

## 持久续接与状态复用

无 Outbox 的 SQL Store 可以在 Next 提交后保留 live permit，直接执行下一步骤，无需再次 Claim。每个检查点仍持久化，Effect 仍原子提交；新 Fence 使旧租约失效，attempt 重置，generation 增加。默认局部窗口四步，MaxLocalSteps=1 禁用。Wait、Complete、重试、不同 kind 与窗口结束走正常队列路径。此机制与 ReplaySafe 步骤融合不同，后者允许省略可重放的纯计算检查点。

Continue、GoTo、Wait 配合 workflow.WithUnchanged() 只用于状态（包括嵌套引用）完全未改变的情况。融合窗口全部保持状态才复用原编码；SQL/Redis 可省略对应 Next/Wait 的 payload 写入，旧适配器仍可使用 Transition.Payload。等待未到的回调保持原检查点。Fence、generation、租约依然持久化，不是任意状态增量更新。

Spec.ReuseLocalState 是显式选择。局部 handler 只缓存一个已确认 Advance 的解码后继，核对 ID、kind、version、generation、replay、attempt 和编码字节后使用；Effect、异步边界、重试及新 claim 清除缓存。状态必须可无损编解码，handler 不得保留或异步修改可变引用。

## 租约与唤醒

每个 Worker.Run 共享续租 ticker 与活跃租约登记，覆盖 handler 和持久提交阶段；短步骤无需续租，单独续租最多八个并发 RPC。租约级登记确保旧续租错误不会取消新续接。BatchRenewer 可用时，SQL 共用最多 64 个独立 Fence UPDATE 的有界事务，Redis 走 64 命令 EVALSHA pipeline，仅明确 NOSCRIPT 回退。零影响行数可能源于时间精度，需核对同一活跃 Fence，不直接判租约丢失。

单进程应用可让生产端和 Worker 共享 queue.Wakeup，提交成功后发送提示。无副作用的普通 SQL 完成操作定向通知结果等待者。SQL 与 Redis 的 Apply 批次通过 `Wakeup.NotifyApplied` 统一处理已确认结果，失败项保留等待订阅，成功批次广播一次就绪提示。Worker 在 Claim 前订阅，空闲时唤醒，仍通过轮询处理外部写入、丢失提示和未来时间。分布式 Notifier 优先。外部事务需要提交后通知或依赖轮询。ReadyProbe 空 Claim 后仅查元数据，正提示仍须执行 Fence Claim。

Plan.EnqueueBatch 在 Store.Transact 中批量提交，SQL 每次 INSERT 最多 32 项及对应 Outbox；其他适配器可回退 Enqueue，Redis 暂存事务。重复 ID 或后续分块失败回滚 SQL 事务。Plan.AwaitResult(ctx, store, jobID, 0) 先订阅再查询，使用定向提示或默认 500ms 轮询，仅重试 ErrResultPending，退出清理订阅。失败或不存在的任务没有结果时会等待到 context 取消，必须设置截止时间。

## 元数据与 I/O 准入

回调投递仅锁身份、状态、等待及调度字段；结果与回调读取仅投影 payload。无 Outbox 的 replay 为条件 UPDATE，Outbox 模式只锁重放及调度元数据。Claim 仍同时读取 checkpoint。Outbox Claim 每组最多更新 100 行。大状态投影基准只反映局部开销，不是端到端性能。

配置共享 Resources 后，实际 Claim、Apply、Advance、Retry、Fail、ApplyBatch 消耗 DatabaseSlots；等待批收集时释放 CPU scope，不提前占数据库许可。业务 Scope.Database 共用资源；续租及 Outbox 维护独立调度，不是全局连接池上限。Effect 使用已有事务，不递归申请数据库许可。DatabaseSlots 默认一，生产按资源约束设置。

## 合批与业务副作用

BatchAdvancer 与 Apply 使用同一个有界 dispatcher。仅确认提交后返回后继 lease。DisableBatchAdvance 恢复逐项续接。独立 Apply/Advance 可以在收集窗口稳定分组，重复 ID、Wait、非显式合批 Effect 阻止重排序。

GoTo、Complete 配合 workflow.BatchEffectOption 显式选择数据库副作用共享回滚；GoTo、Complete 配合 workflow.GroupedEffectOption 配合 queue.NewEffectGroup 将相邻同组独立写入组合为一次批量调用。在合法 Fence 与结果写入后执行；旧租约排除，失败回滚整个块。单项或不支持分组的 Store 执行相同函数一次。必须是独立、不可变、仅数据库写入。普通 Effect 保持单任务事务语义。动态 SQL 子任务在共享提交核心注入汇聚更新；Redis pipeline 内每条脚本独立原子。

ObservePersistence 报告实际派发容量、提交大小、操作类型、持续时间与队列驻留（含数据库许可等待），而非 SQL 语句数；回调必须并发安全且非阻塞。PersistenceShards=2 按稳定 ID 分流两个 dispatcher，可能降低填充率。AdaptiveAdvance 在无竞争时直提；DisableBatchEffects 等为高级兼容开关。资源上限仍有效。

## 自适应提交策略

Auto 默认对符合条件的 Worker 从直提启动，独立探测无 Effect 的 Apply 与 Advance；不会改变 Wait、Effect、Retry、Fail、Renew 的事务语义。显式 Latency、Throughput、旧调优、单并发、Outbox Worker 不参与探测。Latency 直提；Throughput 支持有界合批及显式授权的共享 Effect。策略取决于能力和负载，不按数据库类型分支。

控制器基于成功确认、耗时（含排队和资源等待）、桶化尾延迟及竞争比例进行有界探测。观察窗口至少 128 完成和一秒，竞争至少一半，三合格窗口才启动探测；基线 EWMA 0.2。合批需连续三合格探测窗口、约 15% 以上完成率收益及受控 P95/P99，直提可凭相近吞吐和显著更低 P95 胜出。错误、稀疏负载、探测超时中止；十秒超时后下一次准入或完成恢复原策略。只改变未来提交，按 epoch 忽略旧样本，不重放未知写入。

Auto 收集容量从 min(4, maximum) 启动，限制在 min(2, maximum) 至 min(16, Concurrency)，八次实际收集评估一轮。持续同质满批增加一；稀疏、错误、成本或确认延迟恶化减半，下降后冷却两窗口。收集延迟从至多 100 微秒开始，满批、空闲、稀疏或恶化缩短；适度填充且成本延迟未恶化时才增长，不超过 ApplyDelay。混合 Apply/Advance 不算同质满批。适用的 AdaptiveApply 收集窗口在 min(25 微秒, ApplyDelay) 与 ApplyDelay 间调节。

最新持续负载策略：连续 16 次无竞争完成或长期空闲恢复直提；拒绝探测退避 15/30/60 秒，真实稀疏阶段清除旧证据。批量探测先使用稳定的满容量候选，接受后恢复自适应容量。没有自动 dispatcher 扩容，也不保证全局最优或达到固定吞吐比例。需同 Runner 成对重复测量，参见[性能](../examples/PERFORMANCE.zh-CN.md)。

## DAG 持久化

SQL 使用 `<prefix>_dag_runs`、`<prefix>_dag_nodes`、`<prefix>_dag_edges` 三表，节点组合索引替代 ready 表。Redis 复用现有 Queue Lua 脚本，使用原生 Hash、有序邻接和图级 ZSet。围栏终态、依赖释放、额度补充和下游入队共享事务，结果复用现有存储。普通 Worker 不得领取图专属路由。SQL Outbox 与独立图清理接口尚未提供，Redis 图结果暂不进入普通清理流程。不宣称新增 DAG 专项吞吐数据。详见 [DAG 中文说明](../src/dag/README.zh-CN.md)。
