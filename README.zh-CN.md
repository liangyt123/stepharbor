# StepHarbor

[![License: Apache-2.0](https://img.shields.io/badge/License-Apache--2.0-blue.svg)](LICENSE)

[English](README.md)

**面向 Go 的类型化通用工作流与计算编排框架，支持可选持久化。**

使用同一运行时执行静态流程、异步回调、动态依赖图（DAG）、任务派生、多轮搜索与并行汇聚。业务只提供类型化状态和领域策略；框架负责调度、持久化、租约、恢复与资源准入。

[架构](ARCHITECTURE.zh-CN.md) · [使用指南](GUIDE.zh-CN.md) · [扩展开发](docs/EXTENSIONS.zh-CN.md) · [示例](examples/README.zh-CN.md) · [场景验证](examples/SCENARIOS.zh-CN.md) · [性能](examples/PERFORMANCE.zh-CN.md) · [性能基准](benchmarks/README.zh-CN.md)

## AI 接入

使用 [Agent Skill](.agents/skills/stepharbor/SKILL.md) 指导开发，或通过 CLI / MCP 调用常驻本地服务。已注册的类型化能力共享同一持久执行引擎；内置服务提供 Task 和 DAG 演示。详见[安装、工具及可选 Ollama 评测](docs/AI-INTEGRATION.zh-CN.md)。

## 核心能力

- **类型化编排：** Go 泛型流程、显式分支、持久检查点与异步等待。
- **动态执行：** Spawn/Join、提前决策、直接取消及有界多轮搜索。
- **持久化 DAG：** 多父依赖、运行时追加、按序传递父节点结果、依赖驱动准入与图级取消，支持 SQL 和单实例 Redis。
- **统一调度：** 同一 Worker 支持 SQL 与单实例 Redis；Auto、Latency、Throughput 三种提交偏好。
- **组合计算：** 候选召回与精排、批处理、缓存、资源和累计预算。
- **外部执行：** 稳定执行标识、不可变产物引用及显式对账边界。

## 架构

架构图由当前 Go 源码按所选构建配置自动分析生成，不再手工维护。请在仓库根目录运行：

```sh
go run ./tools/architecture-audit -root . -output ./stepharbor-reports/architecture
go run ./tools/architecture-audit -root . -focus examples/math-discovery -output ./stepharbor-reports/math-discovery
```

第一条命令生成精简分层总览；第二条命令额外生成 Math Discovery 的有界源码调用流图。每次分析都会输出 JSON 证据和 Markdown，Mermaid 图单独写入 `.overview.mmd`，指定 focus 时还会写入 `.callflow.mmd`。Self-CI 会重复生成并检查报告是否逐字节一致。

总览来自当前构建实际包含的 Go 包导入关系；聚焦调用流按 Go 类型信息解析的跨文件调用聚合。它用于导航代码，不等于业务 DAG、运行时轨迹，也不能证明所有分支都会执行。依赖模型输出或业务数据生成的运行时拓扑无法仅靠静态源码得知，必须另行检查规划器、输入 Schema、准入校验、预算和终止条件。

组件职责与执行契约见[架构设计](ARCHITECTURE.zh-CN.md)，分析方法见[架构审计说明](tools/architecture-audit/README.md)。

## 快速开始

新建独立 Go 工程请先阅读[团队接入指南](docs/CONSUMER.zh-CN.md)。以下 API 片段使用 `preset`（`github.com/liangyt123/stepharbor/plugins/storage/preset`）；需要持久工作流 Codec 时使用 `recordcodec`（`github.com/liangyt123/stepharbor/plugins/codec/record`）。

需要 Go 1.25 或更新版本。克隆仓库后从模块根目录运行；SQLite 示例需要 CGO 和 C 编译器。

```sh
git clone https://github.com/liangyt123/stepharbor.git
cd stepharbor
go run ./examples/quickstart
```

### 持久任务

```sh
go run ./examples/quickstart/task
```

业务代码只需声明函数并执行持久任务。以下片段省略错误检查；[完整可运行程序](examples/quickstart/task/main.go)包含所有检查。

```go
result, err := stepharbor.RunTask(ctx, preset.SQLite("app.db"), "double", "1", "job-001", 21,
    func(ctx context.Context, n int) (int, error) {
        return n * 2, nil
    }) // 42
```

参见[应用 API 指南](docs/APPLICATION.zh-CN.md)。Application 复用 Engine、Workflow 与 Search；普通业务优先使用应用 API，底层接口用于自定义集成。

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

## 选择业务 API

| 需求 | 入口 | 示例 |
|---|---|---|
| 单次持久任务 | RunTask | [任务入门](examples/quickstart/task/main.go) |
| 顺序或分支工作流 | Flow + RunFlow | [顺序流程](examples/quickstart/pipeline/main.go) · [条件分支](examples/quickstart/main.go) |
| 多轮搜索与决策 | RunSearch | [自动优化](examples/auto-optimizer/README.zh-CN.md) |
| 递归派生与汇聚 | RunTree | [递归研究场景](examples/deep-research/README.zh-CN.md) |
| 动态依赖、多父汇合 | BindDAG | [深度研究 DAG](examples/deep-research/README.zh-CN.md) |
| 单轮并行分发 | FanOut | [群聊](examples/group-chat/README.zh-CN.md) |
| 长期服务、多计划及异步回调 | Open / Bind / Start / Close | [支付](examples/payment/README.zh-CN.md) |

简单阶段使用 `Transform`，显式结果及事务效果使用 `Do`，回调使用 `Await`，分支使用 `Stage.To`。所有持久执行入口复用同一个 Plan、Worker 与存储契约。推荐和匹配可以直接在 Go 中运行。

## 持久化依赖图

BindDAG 复用已有 Workflow、Worker 与结果存储。节点依赖全部成功且存在图内并发额度时即可入队，不必等待无关节点。动态拓扑使用 Create / Append / Seal，固定图使用 Run。参见 [DAG 中文说明](src/dag/README.zh-CN.md) 与 [应用 API](docs/APPLICATION.zh-CN.md)。

## 示例

| 示例 | 计算范式 | 运行入口 |
|---|---|---|
| [快速开始](examples/quickstart/README.zh-CN.md) | 类型化分支 | `go run ./examples/quickstart` |
| [房间推荐](examples/room-recommendation/README.zh-CN.md) | 召回精排 | `go run ./examples/room-recommendation` |
| [语音匹配](examples/voice-matching/README.zh-CN.md) | 双向匹配 | `go run ./examples/voice-matching` |
| [活动任务](examples/activity-task/README.zh-CN.md) | 事务积分 | `go run ./examples/activity-task` |
| [智能体](examples/agent-harness/README.zh-CN.md) | 工具循环与审批 | `go run ./examples/agent-harness serve` |
| [持久化审批](examples/durable-review/README.zh-CN.md) | 回调与重启 | `go run ./examples/durable-review serve` |
| [帖子匹配](examples/postmatch/README.zh-CN.md) | 内容流水线 | `POSTMATCH_DEMO=1 go run ./examples/postmatch` |
| [语音房](examples/voice-room/README.zh-CN.md) | 预留与会话 | `go run ./examples/voice-room` |
| [科学发现](examples/scientific-discovery/README.zh-CN.md) | 自适应 Search + 证据 DAG | `go run ./examples/scientific-discovery` |
| [数学研究](examples/math-discovery/README.zh-CN.md) | 自定义题目 DAG + 有界算术验证 | `python3 examples/math-discovery/scripts/deploy.py explore math-001 --topic "费马大定理"` |
| [新闻舆论](examples/market-intelligence/README.zh-CN.md) | 时点证据 | `go run ./examples/market-intelligence` |
| [自动优化](examples/auto-optimizer/README.zh-CN.md) | 实测配置搜索 | `go run ./examples/auto-optimizer` |
| [深度研究](examples/deep-research/README.zh-CN.md) | 共享证据 DAG；递归树场景 | `go run ./examples/deep-research` |
| [流式处理](examples/streaming-etl/README.zh-CN.md) | 批处理与背压 | `go run ./examples/streaming-etl` |
| [多智能体](examples/multi-agent/README.zh-CN.md) | 审核与修订 | `go run ./examples/multi-agent` |
| [模型训练](examples/model-training/README.zh-CN.md) | 异步资源准入 | `go run ./examples/model-training` |
| [自动化测试](examples/automated-testing/README.zh-CN.md) | DAG 测试矩阵与发布门禁 | `go run ./examples/automated-testing` |
| [项目自验证](examples/self-ci/README.zh-CN.md) | 真实工程检查编排 | `go run ./examples/self-ci` |
| [支付工作流](examples/payment/README.zh-CN.md) | 异步支付、对账与退款 | `go run ./examples/payment` |
| [群聊消息分发](examples/group-chat/README.zh-CN.md) | 分片广播与离线历史 | `go run ./examples/group-chat` |

## 验证

```sh
go test ./...
go test -race ./...
```

[场景验证](examples/SCENARIOS.zh-CN.md)说明专用数据库、测试矩阵和性能实验。新闻、智能体和训练采用模拟数据；性能样本不代表生产 SLA。任意事务业务写入需 SQL；Fence 不提供外部副作用恰好一次保证。

## 开源协议

本项目采用 [Apache License 2.0](LICENSE) 开源协议。项目归属声明见 [NOTICE](NOTICE)。第三方组件仍适用各自的许可协议。

按业务需求选择缓存入口，参见 [Cache 使用指南](plugins/cache/README.zh-CN.md)，核心执行层不依赖插件。

### 服务优雅关闭

在 Start 的运行 Context 仍有效时调用 `app.Shutdown(shutdownCtx)`：拒绝新 Handle 调用、停止领取任务，同时保持已领取执行窗口的续租、持久化与托管组件。未领取任务和持久等待保留在存储中。超时回退 Close，Handler 必须配合取消；Close 保留立即停止语义。崩溃或未确认租约仍通过过期与 Fence 恢复，不保证关闭前完成整个工作流树。

已确认领取但尚未执行的租约可通过可选 `queue.LeaseReleaser` 归还。内置 SQL、Redis 适配器保留检查点并使旧 Fence 失效；不支持或释放失败时仍依赖租约过期。已中断 Handler 或提交结果不明确的任务不走此路径。

### 默认优雅关闭

`Start(ctx)` 的 Context 取消及 `Close()` 默认触发优雅关闭（`Config.ShutdownTimeout` 默认 30 秒）。`Shutdown(ctx)` 指定期限，`Abort()` 显式立即取消。持久等待和未领取任务保留。工作流 Drain 期间托管依赖继续运行；独立外部服务仍需正确注册生命周期。不响应 Context 的 Handler 可能延迟最终清理。

## 贡献者格式化 Hook

克隆后执行 `bash scripts/install-hooks.sh`。版本化 pre-commit Hook 使用 Go 工具链的 `gofmt` 检查实际暂存区内容（包括部分暂存），不自动修改工作区或暂存区。未格式化或语法错误时拒绝提交。已有自定义 Hook 时安装脚本会拒绝覆盖，请手动整合。可执行 `bash scripts/test-hooks.sh` 在临时仓库验证 Hook。GitHub API 提交不触发本地 Hook，远程发布前仍须执行真实格式化，合并前 CI 必须通过。

同一 Hook 仅在暂存的 `.github/workflows/*.yml` 或 `*.yaml` 发生改动时使用 actionlint 检查实际暂存内容。执行 `go install github.com/rhysd/actionlint/cmd/actionlint@v1.7.7` 安装，并将 Go 二进制目录加入 PATH。缺少 actionlint 时仅拒绝工作流提交。GitHub API 远程发布前需对拟提交的工作流内容运行 actionlint，本地 Hook 无法拦截 API 写入。

### Agent 指令加载

先阅读 [AGENTS.md](AGENTS.md) 和 [StepHarbor Skill](.agents/skills/stepharbor/SKILL.md)。优先使用编码代理原生指令及 Skill 发现机制；不支持时显式读取目标 ref 的文件。按需加载相关参考文档和能力指南。仓库不再安装 AI 上下文注入 Hook，Git pre-commit 和必需 CI 检查继续保留。

其他团队及业务工程参见[多仓库联合开发最佳实践](docs/DEVELOPMENT-WORKSPACE.zh-CN.md)：固定框架源码版本、Go Workspace、Skill 发现、联合验证和上游贡献。
