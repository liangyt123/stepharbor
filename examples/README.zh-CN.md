# 示例索引

[English](README.md)

22 个可执行示例，分别验证通用计算模式。各示例提供运行方式、预期结果与能力边界。架构文档从当前源码自动生成，不手工维护 README 图。

在仓库根目录运行 `python3 scripts/generate-example-architecture.py`（需 Go、Python 3.9+、Graphviz `dot`），打开 `examples/<name>/architecture/architecture.html`；仅生成数学研究示例时增加 `--example math-discovery`。Self-CI 比较独立生成的报告，官网发布同一批生成文档。报告是本地构建产物，不提交手工绘制图。

**[在线查看全部示例架构](https://liangyt123.github.io/stepharbor/architectures-zh.html)**：无需安装工具，直接打开官网最近一次成功发布的 main 版本。

| 示例 | 计算范式 | 运行入口 | 架构预览 |
|---|---|---|---|
| [快速开始](quickstart/README.zh-CN.md) | 类型化分支 | `go run ./examples/quickstart` | [在线预览](https://liangyt123.github.io/stepharbor/architecture-quickstart.html) |
| [房间推荐](room-recommendation/README.zh-CN.md) | 召回精排 | `go run ./examples/room-recommendation` | [在线预览](https://liangyt123.github.io/stepharbor/architecture-room-recommendation.html) |
| [语音匹配](voice-matching/README.zh-CN.md) | 双向匹配 | `go run ./examples/voice-matching` | [在线预览](https://liangyt123.github.io/stepharbor/architecture-voice-matching.html) |
| [活动任务](activity-task/README.zh-CN.md) | 事务积分 | `go run ./examples/activity-task` | [在线预览](https://liangyt123.github.io/stepharbor/architecture-activity-task.html) |
| [智能体](agent-harness/README.zh-CN.md) | 工具循环与审批 | `bash examples/agent-harness/demo.sh` | [在线预览](https://liangyt123.github.io/stepharbor/architecture-agent-harness.html) |
| [机器人 System 1](robot-system1/README.zh-CN.md) | 有界反射仿真与重放验收 | `go run ./examples/robot-system1` | [在线预览](https://liangyt123.github.io/stepharbor/architecture-robot-system1.html) |
| [持久化审批](durable-review/README.zh-CN.md) | 回调与重启 | `go run ./examples/durable-review serve` | [在线预览](https://liangyt123.github.io/stepharbor/architecture-durable-review.html) |
| [帖子匹配](postmatch/README.zh-CN.md) | 内容流水线 | `POSTMATCH_DEMO=1 go run ./examples/postmatch` | [在线预览](https://liangyt123.github.io/stepharbor/architecture-postmatch.html) |
| [语音房](voice-room/README.zh-CN.md) | 预留与会话 | `go run ./examples/voice-room` | [在线预览](https://liangyt123.github.io/stepharbor/architecture-voice-room.html) |
| [科学发现](scientific-discovery/README.zh-CN.md) | 自适应 Search + 证据 DAG | `go run ./examples/scientific-discovery` | [在线预览](https://liangyt123.github.io/stepharbor/architecture-scientific-discovery.html) |
| [数学研究](math-discovery/README.zh-CN.md) | 自定义题目 DAG + 有界算术验证 | `python3 examples/math-discovery/scripts/deploy.py explore math-001 --topic "费马大定理"` | [在线预览](https://liangyt123.github.io/stepharbor/architecture-math-discovery.html) |
| [新闻舆论](market-intelligence/README.zh-CN.md) | 时点证据 | `go run ./examples/market-intelligence` | [在线预览](https://liangyt123.github.io/stepharbor/architecture-market-intelligence.html) |
| [自动优化](auto-optimizer/README.zh-CN.md) | 实测配置搜索 | `go run ./examples/auto-optimizer` | [在线预览](https://liangyt123.github.io/stepharbor/architecture-auto-optimizer.html) |
| [深度研究](deep-research/README.zh-CN.md) | 共享证据 DAG；递归树场景 | `go run ./examples/deep-research` | [在线预览](https://liangyt123.github.io/stepharbor/architecture-deep-research.html) |
| [流式处理](streaming-etl/README.zh-CN.md) | 批处理与背压 | `go run ./examples/streaming-etl` | [在线预览](https://liangyt123.github.io/stepharbor/architecture-streaming-etl.html) |
| [多智能体](multi-agent/README.zh-CN.md) | 审核与修订 | `go run ./examples/multi-agent` | [在线预览](https://liangyt123.github.io/stepharbor/architecture-multi-agent.html) |
| [模型训练](model-training/README.zh-CN.md) | 异步资源准入 | `go run ./examples/model-training` | [在线预览](https://liangyt123.github.io/stepharbor/architecture-model-training.html) |
| [自动化测试](automated-testing/README.zh-CN.md) | DAG 测试矩阵与发布门禁 | `go run ./examples/automated-testing` | [在线预览](https://liangyt123.github.io/stepharbor/architecture-automated-testing.html) |
| [项目自验证](self-ci/README.zh-CN.md) | 真实工程检查编排 | `go run ./examples/self-ci` | [在线预览](https://liangyt123.github.io/stepharbor/architecture-self-ci.html) |
| [支付工作流](payment/README.zh-CN.md) | 异步支付、对账与退款 | `go run ./examples/payment` | [在线预览](https://liangyt123.github.io/stepharbor/architecture-payment.html) |
| [群聊消息分发](group-chat/README.zh-CN.md) | 分片广播与离线历史 | `go run ./examples/group-chat` | [在线预览](https://liangyt123.github.io/stepharbor/architecture-group-chat.html) |
| [数据驱动工作流](data-driven-workflow/README.zh-CN.md) | 版本化定义编译为注册 DAG 能力 | `go run ./examples/data-driven-workflow` | [在线预览](https://liangyt123.github.io/stepharbor/architecture-data-driven-workflow.html) |

`internal/exampletest` 是示例专用测试辅助包，复用根目录 `internal/scenariotest`，不是业务示例或公开 API。仅使用专用测试数据库。`internal/demoruntime` 提供可运行示例共用的本地 SQLite 与 Worker 装配，不是另一套执行引擎或公开 API。

[架构](../ARCHITECTURE.zh-CN.md) · [场景验证](SCENARIOS.zh-CN.md) · [性能](PERFORMANCE.zh-CN.md)

## API 选择

- 单次计算：RunTask、RunFlow、RunSearch、RunTree。
- 长期运行或组合应用：Open / Bind / Start / Close，使用 WithApp 管理作用域。
- 支付、活动、群聊保留事务效果与持久化边界。
- 自动化测试和深度研究 HTTP 服务使用 BindDAG；旧 Search 与 Tree 场景保留为回归测试。
- 科学发现保留 Search 实验决策，收敛后显式提交证据核验 DAG。
- 跨进程审批及原子业务提交保留底层队列接口；无状态推荐与匹配不需要持久化 Worker。

高级示例不必强行使用同一 API；优先选择能表达业务语义的最小接口。

## 示例规范

普通持久化业务优先使用公开 Application API。默认命令聚焦正常业务路径；故意重复提交、重启和故障注入放在测试或明确命名的可选演示中。保留必要的业务校验以及集成测试依赖的轻量结果检查。明确标记模拟服务和底层高级用法，不为缩短代码而删除事务、身份与恢复边界。

跨进程智能体与审批保留原始队列 ID；语音房与帖子匹配保留事务内入队。服务端统一通过 Engine 装配，而不是用 RunFlow 替代这些契约。

服务示例启动时初始化表结构及可选演示基础数据，不自动提交业务任务。API 测试使用隔离数据库启动同一服务，通过请求验证正常及重复提交；无法由 HTTP 表达的故障场景保留底层恢复测试。
