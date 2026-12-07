# StepHarbor

[![License: Apache-2.0](https://img.shields.io/badge/License-Apache--2.0-blue.svg)](LICENSE)

[English](README.md)

**面向 Go 的类型化持久工作流与通用计算编排框架。**

使用同一运行时执行静态流程、异步回调、动态依赖图（DAG）、任务派生、多轮搜索与并行汇聚。业务只提供类型化状态和领域策略；框架负责调度、持久化、租约、恢复与资源准入。

[架构](ARCHITECTURE.zh-CN.md) · [使用指南](GUIDE.zh-CN.md) · [扩展开发](docs/EXTENSIONS.zh-CN.md) · [示例](examples/README.zh-CN.md) · [场景验证](examples/SCENARIOS.zh-CN.md) · [性能](examples/PERFORMANCE.zh-CN.md)

## AI 接入

使用 [Agent Skill](skills/stepharbor/SKILL.md) 指导开发，或通过 CLI / MCP 调用常驻本地服务。已注册的类型化能力共享同一持久执行引擎；内置服务提供 Task 和 DAG 演示。详见[安装、工具及可选 Ollama 评测](docs/AI-INTEGRATION.zh-CN.md)。

## 核心能力

- **类型化编排：** Go 泛型流程、显式分支、持久检查点与异步等待。
- **动态执行：** Spawn/Join、提前决策、直接取消及有界多轮搜索。
- **持久化 DAG：** 多父依赖、运行时追加、按序传递父节点结果、依赖驱动准入与图级取消，支持 SQL 和单实例 Redis。
- **统一调度：** 同一 Worker 支持 SQL 与单实例 Redis；Auto、Latency、Throughput 三种提交偏好。
- **组合计算：** 候选召回与精排、批处理、缓存、资源和累计预算。
- **外部执行：** 稳定执行标识、不可变产物引用及显式对账边界。

## 架构

```mermaid
flowchart TD
  A["应用策略"] --> B["search · matching · retrieval"]
  A --> C["workflow"]
  B --> C --> D["worker · recovery"]
  B --> H["orchestration"]
  A --> DAG["dag.Store"]
  DAG --> C
  DAG --> E
  H --> E["queue.Store"]
  D --> E
  E --> F["SQLite · PostgreSQL · MySQL"]
  E --> G["单实例 Redis"]
  D --> I["operation · batch · scheduler · resource"]
  A -.-> J["budget · executor · artifact"]
  K["engine · lifecycle"] -.-> D
  K -.-> I
```

完整分层、持久化与动态任务时序见[架构设计](ARCHITECTURE.zh-CN.md)。

## 快速开始

需要 Go 1.24 或更新版本。克隆仓库后从模块根目录运行；SQLite 示例需要 CGO 和 C 编译器。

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
result, err := stepharbor.RunTask(ctx, stepharbor.Config{
    Storage: stepharbor.SQLite("app.db"),
}, "double", "1", "job-001", 21,
    func(ctx context.Context, n int) (int, error) {
        return n * 2, nil
    }) // 42
```

参见[应用 API 指南](docs/APPLICATION.zh-CN.md)。Application 复用 Engine、Workflow 与 Search；普通业务优先使用应用 API，底层接口用于自定义集成。

## 选择业务 API

| 需求 | 入口 | 示例 |
|---|---|---|
| 单次持久任务 | RunTask | [任务入门](examples/quickstart/task/main.go) |
| 顺序工作流 | Flow + RunFlow | [流程入门](examples/quickstart/pipeline/main.go) |
| 多轮搜索与决策 | RunSearch | [自动优化](examples/auto-optimizer/README.zh-CN.md) |
| 递归派生与汇聚 | RunTree | [递归研究场景](examples/deep-research/README.zh-CN.md) |
| 动态依赖、多父汇合 | BindDAG | [深度研究 DAG](examples/deep-research/README.zh-CN.md) |
| 单轮并行分发 | FanOut | [群聊](examples/group-chat/README.zh-CN.md) |
| 长期服务、多计划及异步回调 | Open / Bind / Start / Close | [支付](examples/payment/README.zh-CN.md) |

简单阶段使用 Transform，显式结果及事务效果使用 Do，回调使用 Await，任意分支使用 Spec。所有持久执行入口复用同一个 Plan、Worker 与存储契约；推荐和匹配也可以不使用持久化运行时。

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

### Agent 指令加载

支持 Codex Hook 的运行环境可使用仓库内的 `.codex/hooks.json`。
在 Codex 中审查并信任仓库 Hook 后，SessionStart、UserPromptSubmit、
SubagentStart 会重新读取 AGENTS.md、Skill 和参考文档，并注入当前内容
及 SHA-256 指纹。缺少文档时，支持阻断的会话启动或提示提交会被阻断；
子 Agent 启动只支持注入停止指令，并非强制阻断。
其他 Agent 可执行 `python3 scripts/agent-context.py` 并将输出作为上下文，
仅使用 GitHub API 的 Agent 则必须在写入前读取目标 ref 上的对应文件。

Hook 不会自动修改全局配置，也不能保证模型遵守全部规则。
Git pre-commit、CI 和 main 必需状态检查是独立约束。
请在 GitHub 设置中启用 main 的 PR 合并要求和必需状态检查。
CI 测试 Hook 输出协议，不等同于实际 Codex 客户端验收。
