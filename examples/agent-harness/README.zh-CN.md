# 智能体执行框架

[English](README.md)

[示例索引](../README.zh-CN.md) · [总体架构](../../ARCHITECTURE.zh-CN.md)

## 概述

模型提出动作，工作流执行白名单、最大轮次限制和发布前人工审批；模拟工具通过持久回执实现幂等。

## 架构

```mermaid
flowchart TD
  N0["模型提议"]
  N1["检查动作白名单"]
  N2["审批或工具执行"]
  N3["记录回执"]
  N4["下一轮或结束"]
  N0 --> N1
  N1 --> N2
  N2 --> N3
  N3 --> N4
```

**复用模块：** workflow, worker, queue, callbacks.

## 运行

在仓库根目录使用 Go 1.24+；SQLite 需要 CGO 和 C 编译器。其他存储后端参见[场景验证](../SCENARIOS.zh-CN.md)。

```sh
go test -v -run TestAgentHarnessScenario ./examples/agent-harness
```

启动 serve 后另开终端 enqueue；日志中获取审批 key，用 approve 指令显式批准，再用 result 查询。所有命令使用同一 AGENT_DB 文件，重启可恢复。每次提交使用新 ID。发布必须审批，拒绝或超时均结束；工具回执是模拟副作用的全部。真实工具需持久幂等和鉴权。

### 详细命令

按顺序执行以下命令，服务与客户端使用不同终端。根据日志和响应替换示例 ID、key 或地址。

```sh
go run ./examples/agent-harness serve
```

```sh
go run ./examples/agent-harness enqueue demo-1 "Research Go worker scheduling"
# 复制 serve 输出的审批 key
go run ./examples/agent-harness approve demo-1 <KEY> yes
go run ./examples/agent-harness result demo-1
```

```sh
go test -v -run TestAgentHarnessScenario ./examples/agent-harness
STEPHARBOR_SCENARIO_LOAD=1 go test -v -run TestAgentHarnessScenario ./examples/agent-harness
```

## 预期结果

集成测试覆盖审批、拒绝、超时、重启与重复工具回执。

## 能力边界

模拟模型与工具；轮次限制不是 token 或资金预算。

## 运行时与退出契约

serve 通过 Engine 注册持久化工作流并使用统一资源协调器；enqueue、approve、result 仍是独立存储客户端，保留原始任务 ID 和跨进程协议。

首次使用空数据库时，应先完成单进程建表，再运行其他 CLI 或 Worker；不要让多个进程并发执行自动迁移。生产部署应由独立迁移步骤完成 DDL。

通用 Agent Loop、工具授权及持久化审批已迁入 [plugins/harness](../../plugins/harness/README.md)，本例仅配置业务策略和模拟模型/工具。DeepSeek 兼容仍处于设计阶段。
