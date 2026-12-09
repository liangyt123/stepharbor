# 扩展开发指南

[English](EXTENSIONS.md) · [应用 API](APPLICATION.zh-CN.md) · [总体架构](../ARCHITECTURE.zh-CN.md)

普通业务使用 Task、Flow、Search、Tree 或 FanOut；需要改变执行策略时通过应用扩展接入，不另建执行引擎。以下 Go 片段省略导入及部分业务实现；完整契约测试位于根目录 extension_contract_test.go 与 src/middleware。

## 1. 中间件

以下示例使用 `plugins/storage/sqlite`（sqlite 包）及 `plugins/codec/record`（record 包），不是根包的存储构造函数。

全局 Config.Middleware 包裹各计划的局部中间件，按照声明顺序进入、逆序退出。每次 handler 调用可能重试；观察到成功不等于持久化提交成功。

```go
limit, err := middleware.Limit(32)
if err != nil { return err }
cfg := stepharbor.Config{
    Storage: sqlite.Storage("app.db"),
    RecordCodec: record.RecordOptions{},
    Middleware: []worker.Middleware{
        middleware.Observe(func(o middleware.Observation) {
            log.Printf("%s attempt=%d duration=%s err=%v",
                o.Kind, o.Attempt, o.Duration, o.Err)
        }),
        limit,
    },
}
```

Limit 使用同一实例共享并发限制，超限返回 ErrBusy 并进入重试策略，不阻塞等待许可。重试耗尽可能失败；它不是 HTTP 入口限流，也不是持久化并发预算。Observe 回调必须并发安全、快速返回。Authorize 在每次执行尝试时检查权限，拒绝为永久错误；不能代替业务入口鉴权。自定义中间件应调用 next，保留原始任务身份、错误与 Transition，不独立重放外部副作用。

生产指标、链路追踪与性能分析接入见[观测插件指南](../plugins/observability/README.md)。Handler 尝试和持久化阶段耗时不能作为任务最终成功的计数。

## 2. 每个计划的执行策略

```go
cfg.ConfigureWorker = func(info stepharbor.WorkerInfo, w *worker.Config) error {
    if info.Role == stepharbor.ChildWorker {
        w.Concurrency = 8
        w.Timeout = 20 * time.Second
        w.Lease = 30 * time.Second
    }
    w.Recovery = recovery.Policy{
        MaxAttempts: 3,
        BaseDelay: time.Second,
        MaxDelay: 10 * time.Second,
    }
    return nil
}
```

角色包括 StandaloneWorker、CoordinatorWorker、ChildWorker。不要替换 Store、Handler、LocalHandler、Kind、Version 或共享 Resources。并发数是每计划的执行限制，不是全应用的资源上限。应用共享 CPU、网络、数据库与 Live Permit；执行等待时是否释放 CPU 取决于调度器资源作用域。外部调用必须遵守上下文。recovery.Permanent(err) 保留原始错误且禁止自动重试。业务必须独立保证外部操作幂等。

## 3. 组件生命周期

对于实现 Start(context.Context) error 与 Close() 的组件，使用 App.Use 配合 WithComponent(lifecycle.Manage(...))：

```go
if err := app.Use("transform", stepharbor.WithComponent(lifecycle.Manage(op))); err != nil {
    return err
}
// 此处绑定所有计划，然后调用 app.Start(ctx)。
```

一般组件可用 App.Use 注册 lifecycle.Component；返回 Runner、清理函数与错误。启动按注册顺序，组件并发执行，错误触发取消，退出后逆序清理。启动失败时先取消上下文再清理已打开组件。不要在组件内同步调用 App.Close。已构造但尚未注册或启动的资源由构造者负责清理。

## 4. 自定义存储

CustomStorage 接收 func(context.Context) (stepharbor.StorageAdapter, error)。Adapter 提供 Base（DurableStore）、Child（queue.Store）、Join（orchestration.SpawnBackend）、Tree（orchestration.TreeLifecycle）及可选 Close。

| 接口 | 必须满足的语义 |
|---|---|
| Base | 事务、租约围栏、回调、结果、状态、恢复、取消 |
| Child | 子任务终态与汇聚收据原子提交 |
| Join | 一致的成员关系、结果及提前决策 |
| Tree | 级联取消意图、围栏及中断恢复 |
| Close | 仅释放应用拥有的资源 |

四个接口须属于同一一致性和事务域。初始化失败的 opener 自己清理资源；成功返回后由 App 管理 Close。仅实现接口不能证明一致性，第三方适配器应通过独立的并发、失败注入与恢复验证。可参考 extension_contract_test.go 的 SQLite 自定义适配器测试和 [持久化设计](PERSISTENCE.zh-CN.md)。

## 5. 验证扩展

```sh
go test -count=1 .
go test -race ./src/middleware ./src/lifecycle ./src/scheduler ./src/recovery
go test -race ./...
```

检查成功与错误传播、永久失败、重复回调、资源释放、启动回滚、租约失效及存储原子性。完整后端验证见 [场景验证](../examples/SCENARIOS.zh-CN.md)。测试通过不代表真实外部服务恰好一次执行。

## 6. 可选执行策略插件

`workflow.Spec.InlinePolicy` 接收执行计划副本，只允许降低连续执行上限或在已声明边上保留检查点。Core 在构建期拒绝非法提案，不允许插件扩大 ReplaySafe 权限或修改业务处理器。默认行为不变。`plugins/optimizer.Linear` 提供保守的分支、汇合检查点策略，可选限制单次执行长度。该策略可能增加持久化并改变重试粒度，仅在业务允许时启用；已部署流程更改检查点策略时使用新版本。中间件仍负责运行时调用链。策略失败时 Build 返回错误，不静默回退。

## 7. 可选资源及 Worker 策略插件

`plugins/admission` 复用 scheduler 弹性通道与 operation.NetworkPolicy，按业务明确分类的过载错误暂停通道。多个 Operation 可共享控制器；错误分类和重试策略由业务负责，仅进程内协调。`plugins/tuning.ByRole` 通过 Config.ConfigureWorker 选择已有 Worker 性能模式，Auto 沿用自适应持久化控制器。两个插件均不创建 Worker、不替换存储、不自行重试调用。配置及限制见插件 README。

## 可选缓存插件

普通数据、查询加载、多级批量缓存、单个活跃资源及带版本的向量使用不同策略。先按业务意图阅读 [Cache 使用指南](../plugins/cache/README.zh-CN.md)，选择推荐的现有入口，不需要先了解内部调度机制。

## 可选搜索策略插件

`plugins/search` 提供类型化自适应束搜索和公平交错候选分配，复用 `src/rank`；应用保留领域评分、去重、合法性判断与持久化编排。参见[插件说明](../plugins/search/README.md)。

`plugins/lean` 提供可选的本地版本化 Lean 诊断会话，应用负责源代码可信性及证明认证。参见 [Lean 插件](../plugins/lean/README.md)。

`plugins/llm/ollama.GenerateJSON[T]` 复用 `src/httpkit`，提供本地模型结构化 JSON 生成与严格类型解码；提示词、模型参数、业务校验仍由应用负责。参见 [Ollama 插件](../plugins/llm/ollama/README.md)。

`plugins/lean.Project.Check` 复用独立 Lean 进程、超时与有界输出；数学命题和公理校验仍由应用负责。

`plugins/knowledge` 提供类型化 SQLite 知识目录、作用域隔离、有界优先级查询；业务验证及相关度由调用方负责。参见[知识库插件](../plugins/knowledge/README.md)。

`plugins/search.NewHistory` 提供泛型历史状态观察（访问次数、前驱、重复指纹、停滞、祖先循环），不维护持久化状态，也不擅自判定领域等价。

`plugins/search.AppendOnce` 与 `AwaitTerminal` 复用现有 DAG Handle，收敛节点自身负责的确定性扩展对账和终态观察。必须使用稳定的检查点 ID；存在外部生产者的图不得自动封闭。

`plugins/search.RunGraph` 与 `RunExpandingGraph` 收敛封闭图和节点自扩展图的单次应用装配与恢复，复用 `stepharbor.Open`、`BindDAG` 和既有图句柄。

### 底层批处理和协议边界

类型化请求/应答队列统一使用 `batch.OpenProcessor`；传入 `batch.DefaultProcessorConfig()` 使用默认限制，或显式传入 `ProcessorConfig` 保留零容量（无缓冲）或零等待（立即收集）。所有者关闭时调用 Close 并等待 Done。`Submit`、`TrySubmit` 和 `SubmitWhile` 分别提供阻塞准入、立即拒绝过载和资源感知等待。`Run`/`RunGrouped` 用于调用方持有的通道，`Sink` 用于可重放而不要求确认的副作用；持久化写入仍由 Queue/Worker 契约负责。直接协议客户端使用 `src/service/wire.NewClient`，通用相似度计算位于 `src/similarity`，图身份与校验函数位于 `src/dag/model`。
