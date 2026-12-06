# 快速开始

[English](README.md)

[示例索引](../README.zh-CN.md) · [总体架构](../../ARCHITECTURE.zh-CN.md)

## 概述

纯 Go 类型化流程：清理输入并选择已声明的分支，不需要数据库、队列或外部服务。

## 架构

```mermaid
flowchart TD
  A["输入"] --> B["规范化"]
  B -->|非空| C["问候"]
  B -->|空| D["默认问候"]
  C --> E["结果"]
  D --> E
```

**复用模块：** workflow.

## 运行

在仓库根目录使用 Go 1.24+；SQLite 需要 CGO 和 C 编译器。其他存储后端参见[场景验证](../SCENARIOS.zh-CN.md)。

```sh
go run ./examples/quickstart
```

直接使用 Plan.Execute，默认分支输出 Hello, world!，非空输入输出 Hello, StepHarbor!。

## 预期结果

输出 Hello, StepHarbor! 与 Hello, world!。

## 能力边界

直接调用 Plan.Execute，不演示持久化 Worker。


## 持久任务入门

运行 `go run ./examples/quickstart/task`，输出 `Result: 42`。此入口使用公开的 Application API，与本目录原有的纯 Go 分支示例不同；详见[应用指南](../../docs/APPLICATION.zh-CN.md)。

## 顺序工作流入门

运行 `go run ./examples/quickstart/pipeline`，使用 `workflow.Flow` + `workflow.Transform` 声明两个持久步骤，并通过 `stepharbor.RunFlow` 执行，输出 `Hello, StepHarbor!`。
