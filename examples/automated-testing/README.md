# Automated testing / 自动化测试

[Examples / 示例索引](../README.md) · [Architecture / 总架构](../../ARCHITECTURE.md)

## Overview / 概述

A durable test coordinator runs independent regression checks in parallel, retries only infrastructure failures once, preserves every attempt and produces a fail-closed release decision. An assertion failure is a test outcome, not a reason to retry until green.

持久化测试协调器并行执行回归测试，仅对基础设施失败复测一次，保留每次执行结果，并生成默认拒绝放行的发布门禁。断言失败属于业务测试结果，不允许反复重试直到通过。

## Architecture / 架构流程

```mermaid
flowchart TD
  A["Test suite / 测试计划"] --> B["Search Generate / 生成用例"]
  B --> C["Spawn parallel checks / 并行测试"]
  C --> D["Durable Join / 持久汇聚"]
  D --> E{"Infrastructure failure and retry left / 可复测"}
  E -->|Yes 是| B
  E -->|No 否| F["Attempt history and report / 历史与报告"]
  F --> G{"All final outcomes pass / 全部通过"}
  G -->|Yes 是| H["Release allowed / 允许发布"]
  G -->|No 否| I["Blocked / 拒绝发布"]
```

**Reusable packages / 复用模块:** search, orchestration, workflow, worker, queue.

## Run / 运行

From the module root with Go 1.24+ and CGO for SQLite. Other backends use the dedicated test environment variables in [SCENARIOS](../SCENARIOS.md).

从仓库根目录运行；SQLite 需要 CGO 与 C 编译器。其他后端使用场景指南中的专用测试环境变量。

```sh
go test -v ./examples/automated-testing
```

## Expected behavior / 预期结果

Four cases produce six attempts: a passing check, a genuine assertion failure, a simulated transient outage and a simulated persistent outage. Plans are reconstructed after the first durable spawn. A separate green suite verifies the positive gate. Tests cover SQLite, PostgreSQL, MySQL and standalone Redis.

四个用例共六次执行：正常通过、真实断言失败、模拟短暂故障和模拟持续故障。首次 Spawn 后重建 Plan；另一个全绿测试计划验证允许放行路径。测试覆盖四种存储后端。

## Boundaries / 能力边界

The sample checks a real integer parser but simulates infrastructure outages. It does not execute arbitrary commands, discover repository tests automatically, launch browsers, or deploy releases. A production runner may implement Check with an allowlisted isolated service. A timed-out or incomplete search must never authorize deployment.

示例实际校验整数解析，基础设施故障为模拟。不会执行任意命令、自动发现仓库测试、启动浏览器或真正发布。生产执行器可通过 Check 接入白名单隔离服务；超时或未完成的搜索不得作为发布许可。
