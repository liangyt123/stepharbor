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


## Test orchestration platform / 测试编排平台

The extended example uses a revision-bound matrix of environments and
ordered stages. Unit-stage failures block integration. Only a confirmed
terminal infrastructure outcome may be retried once; a lost or unresolved
remote execution blocks release and requires reconciliation. The runner is
an injected Executor; the workflow stores immutable Artifact references.

扩展版本按代码版本组织环境矩阵与有序阶段。单元测试门禁不通过就不执行集成测试。
只有已确认终态的基础设施故障允许复测一次；远端状态未知则阻止放行、等待对账。
使用 Executor 接入执行服务，Artifact 保存不可变证据。

```mermaid
flowchart TD
  A["Revision and test matrix / 版本与矩阵"] --> B["Unit stage / 单元阶段"]
  B --> C["Parallel runner executions / 并行执行"]
  C --> D["Durable join and evidence / 持久汇聚"]
  D -->|Confirmed infrastructure failure / 已确认故障| C
  D -->|Assertion or unresolved / 断言失败或未知| F["Block release / 拒绝放行"]
  D -->|All pass / 全部通过| E["Integration stage / 集成阶段"]
  E --> G["Parallel executions and gate / 并行执行与门禁"]
  G -->|All pass / 全部通过| H["Report and release allowed / 报告与允许放行"]
  G -->|Not pass / 未通过| F
```

- `platform.go`: matrix expansion, stage gating, selective retry, Executor
  adapter, callback inspection and Artifact verification.
- `platform_test.go`: four-backend HTTP fixture integration, replay of a
  completed remote call, seven green attempts and four blocked attempts,
  plus queued-execution callback/timeout unit checks.

运行：`go test -v ./examples/automated-testing`。
测试通过真实 HTTP Executor 客户端调用本地注册的解析检查；环境名称只是矩阵标签，
没有启动真实 Windows/Linux 容器。模拟服务的回执保存在内存，生产必须提供持久化
执行账本、隔离环境、经过鉴权的回调和明确的执行超时/取消协议。
回调仅作为唤醒信号，执行器 Inspect 才是判定依据。此示例不自动部署、不执行任意命令，
也没有接入真实 Go Test、Pytest 或 Playwright 进程。
