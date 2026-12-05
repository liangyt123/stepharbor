# StepHarbor

Typed, durable workflow and computation orchestration for Go.

面向 Go 的类型化持久工作流与通用计算编排框架。

One workflow runtime executes static graphs, asynchronous callbacks, dynamic fan-out/fan-in and bounded iterative search. Optional libraries provide retrieval, ranking, resource admission, durable budgets, external execution and immutable artifacts. Applications supply domain policies.

同一套 Workflow 与 Worker 执行静态流程、异步回调、动态派生汇聚与有界多轮搜索。召回排序、资源准入、累计预算、外部执行与不可变产物均为可选组件，业务策略由应用提供。

[Architecture / 架构](ARCHITECTURE.md) · [Guide / 指南](GUIDE.md) · [Examples / 示例](examples/README.md) · [Validation / 验证](examples/SCENARIOS.md) · [Performance / 性能](examples/PERFORMANCE.md)

## Architecture / 总体架构

```mermaid
flowchart TD
  A["Applications / 应用"]
  B["search, matching, retrieval, rank"]
  C["workflow / 类型化流程"]
  D["worker / 执行与恢复"]
  E["queue.Store / 持久化契约"]
  F["SQL: SQLite, PostgreSQL, MySQL"]
  G["Standalone Redis / 独立 Redis"]
  H["orchestration / Spawn, Join, Cancel"]
  I["operation, batch, scheduler, resource"]
  J["budget, executor, artifact / 外部边界"]
  K["engine, lifecycle / 服务装配"]
  A --> B --> C --> D --> E
  A --> C
  B --> H --> E
  D --> I
  E --> F
  E --> G
  A -. optional .-> J
  K -. manages .-> D
  K -. manages .-> I
```

## Quickstart / 快速开始

Go 1.24+. Run from the module root; SQLite requires CGO and a C compiler.

Go 1.24 或更新版本。从仓库根目录运行；SQLite 需要 CGO 和 C 编译器。

```sh
go run ./examples/quickstart
go run ./examples/room-recommendation
go test -v ./examples/...
```

## Examples / 示例

| Example / 示例 | Pattern / 计算范式 | Entry / 入口 |
|---|---|---|
| [Quickstart / 快速开始](examples/quickstart/README.md) | Typed branches / 类型化分支 | `go run ./examples/quickstart` |
| [Room recommendation / 房间推荐](examples/room-recommendation/README.md) | Recall and rerank / 召回精排 | `go run ./examples/room-recommendation` |
| [Voice matching / 语音匹配](examples/voice-matching/README.md) | Mutual matching / 双向匹配 | `go run ./examples/voice-matching` |
| [Activity task / 活动任务](examples/activity-task/README.md) | Idempotent grouped effects / 幂等分组写入 | `go run ./examples/activity-task` |
| [Agent harness / 智能体](examples/agent-harness/README.md) | Model-tool loop and approval / 工具循环与审批 | `go run ./examples/agent-harness serve` |
| [Durable review / 持久审批](examples/durable-review/README.md) | Callback and restart / 回调重启 | `go run ./examples/durable-review serve` |
| [Postmatch / 帖子匹配](examples/postmatch/README.md) | Content pipeline / 内容流水线 | `POSTMATCH_DEMO=1 go run ./examples/postmatch` |
| [Voice room / 语音房](examples/voice-room/README.md) | Reservation and lifecycle / 预留与会话 | `go run ./examples/voice-room` |
| [Scientific discovery / 科学发现](examples/scientific-discovery/README.md) | Experiments and search / 实验搜索 | `go test -v ./examples/scientific-discovery` |
| [Market intelligence / 新闻舆论](examples/market-intelligence/README.md) | Point-in-time evidence / 时点证据 | `go test -v ./examples/market-intelligence` |
| [Auto optimizer / 自动优化](examples/auto-optimizer/README.md) | Measured configuration search / 实测配置搜索 | `go test -v ./examples/auto-optimizer` |
| [Deep research / 深度研究](examples/deep-research/README.md) | Recursive join / 递归汇聚 | `go test -v ./examples/deep-research` |
| [Streaming ETL / 流式处理](examples/streaming-etl/README.md) | Batching and backpressure / 批处理背压 | `go test -v ./examples/streaming-etl` |
| [Multi-agent / 多智能体](examples/multi-agent/README.md) | Review and revision / 审核与修订 | `go test -v ./examples/multi-agent` |
| [Model training / 模型训练](examples/model-training/README.md) | Async weighted admission / 异步加权准入 | `go test -v ./examples/model-training` |
| [Automated testing / 自动化测试](examples/automated-testing/README.md) | Selective retry and release gate / 选择性复测与门禁 | `go test -v ./examples/automated-testing` |

News, agent and training fixtures are simulated; the optimizer measures local workflow execution, not production-optimal settings. 新闻、智能体与训练为模拟场景；优化器测量本地工作流，并不保证生产最优。

## Worker configuration / Worker 配置

```go
w, err := plan.NewWorker(store, events, worker.Config{
    Concurrency: 8,
})
```

Auto is the default. Latency and Throughput are explicit preferences. Eligible Auto workers conservatively explore direct/batch persistence under sustained load; this is not a global optimizer. Join-aware ChildStore adapters use the same Worker.

默认 Auto，可选 Latency 和 Throughput。符合条件的 Auto Worker 在持续负载下保守探测直接与合批提交，不保证全局最优。动态子任务使用 Join 感知 ChildStore，复用同一 Worker。

SQL and standalone Redis share queue semantics; arbitrary transactional application effects require SQL. Fence protects durable state, not exactly-once external effects. Direct cancellation and explicit retention do not recursively stop external work or collect artifacts.

SQL 与单实例 Redis 共享队列语义；任意事务业务 Effect 需要 SQL。Fence 保护持久状态，不保证外部副作用恰好一次。直接取消与显式回收不会递归终止外部执行或回收产物。
