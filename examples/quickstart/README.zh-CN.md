# 快速开始

[English](README.md)

[示例索引](../README.zh-CN.md) · [总体架构](../../ARCHITECTURE.zh-CN.md)

## 概述

类型化持久流程：清理输入并选择已声明分支，通过 RunFlow 与临时 SQLite 执行，不需要外部服务。

## 架构

**自动生成架构文档：** 在仓库根目录执行 `python3 scripts/generate-example-architecture.py --example quickstart`，打开本示例的 `architecture/architecture.html`。官网示例架构入口发布相同生成结果；不再维护手工图。


**复用模块：** workflow.

## 运行

在仓库根目录使用 Go 1.25+；SQLite 需要 CGO 和 C 编译器。其他存储后端参见[场景验证](../SCENARIOS.zh-CN.md)。

```sh
go run ./examples/quickstart
```

通过公开 Application API 执行，不需要手动循环调用 Plan.Execute。

## 预期结果

输出 `Hello, StepHarbor!`；空输入分支由测试验证。

## 能力边界

RunFlow 管理持久化 Worker 和应用生命周期。


## 持久任务入门

运行 `go run ./examples/quickstart/task`，输出 `Result: 42`。此入口用同一公开 Application API 执行单任务；详见[应用指南](../../docs/APPLICATION.zh-CN.md)。

## 顺序工作流入门

运行 `go run ./examples/quickstart/pipeline`，使用 `workflow.Flow` + `workflow.Transform` 声明两个持久步骤，并通过 `stepharbor.RunFlow` 执行，输出 `Hello, StepHarbor!`。
