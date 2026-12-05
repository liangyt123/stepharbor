# AI Agent Harness / 智能体执行框架

[Examples / 示例索引](../README.md) · [Architecture / 总架构](../../ARCHITECTURE.md)

## Overview / 概述

A model proposes actions; the workflow enforces a whitelist, maximum turns and human approval for publish. Tool receipts provide the mock side-effect boundary.

模型提出动作，工作流执行白名单、最大轮次限制和发布前人工审批；模拟工具通过持久回执实现幂等。

## Architecture / 架构流程

```mermaid
flowchart TD
  A[Model 模型] --> B{Action 动作}
  B -->|Lookup 查询| D[Tool 工具]
  B -->|Publish 发布| C[Durable approval 持久审批]
  C -->|Approved 同意| D
  C -->|Denied or timeout 拒绝或超时| E[Stop 结束]
  D --> A
  B -->|Answer or limit 答案或上限| E
```

**Reusable packages / 复用模块:** workflow, worker, queue, callbacks.

## Run / 运行

From the repository root with Go 1.24+; SQLite examples require CGO and a C compiler.

先启动 serve，再 enqueue；从服务日志复制审批 key，使用 approve 明确批准，最后 result 查询；使用同一 AGENT_DB 重启。

```sh
go test -v -run TestAgentHarnessScenario ./examples/agent-harness
```

## Expected behavior / 预期结果

Approval, rejection, timeout, restart and duplicate tool receipts are checked in integration tests.

集成测试覆盖审批、拒绝、超时、重启与重复工具回执。

## Boundaries / 能力边界

Mock model and tool. Turn limit is not a token or financial budget.

模拟模型与工具；轮次限制不是 token 或资金预算。

## Detailed instructions / 详细使用说明

A small durable model/tool loop. The model proposes actions, but the harness
enforces a whitelist, turn budget and human approval before publishing.
The mock tool's durable receipt is its entire side effect; real tools must
implement their own idempotency contract. No API key or live model required.

Open two terminals from the repository root (Go 1.24+, CGO for SQLite):

```sh
go run ./examples/agent-harness serve
```

```sh
go run ./examples/agent-harness enqueue demo-1 "Research Go worker scheduling"
# Copy the approval key printed by serve.
go run ./examples/agent-harness approve demo-1 <KEY> yes
go run ./examples/agent-harness result demo-1
```

Stop/restart serve with the same AGENT_DB file to resume. Use a fresh ID for
each new task. The CLI is a local trusted operator interface, not a public
authenticated service. The example uses SQLite; the tests exercise SQLite,
PostgreSQL, MySQL and Redis. Implement Model and Tool to connect a real
provider; never execute arbitrary model-generated commands as tools.
The turn limit is not a token or spending limit.

```sh
go test -v -run TestAgentHarnessScenario ./examples/agent-harness
STEPHARBOR_SCENARIO_LOAD=1 go test -v -run TestAgentHarnessScenario ./examples/agent-harness
```
