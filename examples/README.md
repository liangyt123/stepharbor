# Examples / 示例索引

Sixteen executable examples with bilingual instructions, architecture diagrams and explicit boundaries. CLI and test entry points are distinct.

16 个可执行示例均有中英文说明、架构图与能力边界。下表区分 CLI 与测试入口。

| Example / 示例 | Pattern / 计算范式 | Entry / 入口 |
|---|---|---|
| [Quickstart / 快速开始](quickstart/README.md) | Typed branches / 类型化分支 | `go run ./examples/quickstart` |
| [Room recommendation / 房间推荐](room-recommendation/README.md) | Recall and rerank / 召回精排 | `go run ./examples/room-recommendation` |
| [Voice matching / 语音匹配](voice-matching/README.md) | Mutual matching / 双向匹配 | `go run ./examples/voice-matching` |
| [Activity task / 活动任务](activity-task/README.md) | Idempotent grouped effects / 幂等分组写入 | `go run ./examples/activity-task` |
| [Agent harness / 智能体](agent-harness/README.md) | Model-tool loop and approval / 工具循环与审批 | `go run ./examples/agent-harness serve` |
| [Durable review / 持久审批](durable-review/README.md) | Callback and restart / 回调重启 | `go run ./examples/durable-review serve` |
| [Postmatch / 帖子匹配](postmatch/README.md) | Content pipeline / 内容流水线 | `POSTMATCH_DEMO=1 go run ./examples/postmatch` |
| [Voice room / 语音房](voice-room/README.md) | Reservation and lifecycle / 预留与会话 | `go run ./examples/voice-room` |
| [Scientific discovery / 科学发现](scientific-discovery/README.md) | Experiments and search / 实验搜索 | `go test -v ./examples/scientific-discovery` |
| [Market intelligence / 新闻舆论](market-intelligence/README.md) | Point-in-time evidence / 时点证据 | `go test -v ./examples/market-intelligence` |
| [Auto optimizer / 自动优化](auto-optimizer/README.md) | Measured configuration search / 实测配置搜索 | `go test -v ./examples/auto-optimizer` |
| [Deep research / 深度研究](deep-research/README.md) | Recursive join / 递归汇聚 | `go test -v ./examples/deep-research` |
| [Streaming ETL / 流式处理](streaming-etl/README.md) | Batching and backpressure / 批处理背压 | `go test -v ./examples/streaming-etl` |
| [Multi-agent / 多智能体](multi-agent/README.md) | Review and revision / 审核与修订 | `go test -v ./examples/multi-agent` |
| [Model training / 模型训练](model-training/README.md) | Async weighted admission / 异步加权准入 | `go test -v ./examples/model-training` |
| [Automated testing / 自动化测试](automated-testing/README.md) | Selective retry and release gate / 选择性复测与门禁 | `go test -v ./examples/automated-testing` |

The [internal/exampletest](internal/exampletest/) directory is shared test-only glue, not an application or a public API. It builds on [internal/scenariotest](../internal/scenariotest/) and centralizes example fixture setup, worker lifecycle and result collection.

internal/exampletest 是示例公共测试辅助包，不是独立应用或公开 API；复用根目录 internal/scenariotest，集中封装测试环境、Worker 生命周期和结果收集。

[Architecture / 架构](../ARCHITECTURE.md) · [Validation / 场景验证](SCENARIOS.md) · [Performance / 性能](PERFORMANCE.md)

Use disposable test databases; tests may drop example tables. 仅使用专用测试数据库。
