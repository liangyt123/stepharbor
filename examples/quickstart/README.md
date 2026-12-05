# Typed workflow / 类型化工作流

[Examples / 示例索引](../README.md) · [Architecture / 总架构](../../ARCHITECTURE.md)

## Overview / 概述

A pure Go graph normalizes a name and chooses one declared branch. No queue or external service is used.

纯 Go 类型化流程：清理输入并选择已声明的分支，不需要数据库、队列或外部服务。

## Architecture / 架构流程

```mermaid
flowchart TD
  A[Input 输入] --> B[Normalize 清理]
  B -->|Nonempty 非空| C[Greet 问候]
  B -->|Empty 空| D[Default 默认]
  C --> E[Result 结果]
  D --> E
```

**Reusable packages / 复用模块:** workflow.

## Run / 运行

From the repository root with Go 1.24+; SQLite examples require CGO and a C compiler.

所有命令从仓库根目录运行；涉及 SQLite 的示例需要 CGO 与 C 编译器。

```sh
go run ./examples/quickstart
```

## Expected behavior / 预期结果

Prints Hello, StepHarbor! and Hello, world!.

输出 Hello, StepHarbor! 与 Hello, world!。

## Boundaries / 能力边界

This calls Plan.Execute directly, not a durable worker.

直接调用 Plan.Execute，不演示持久化 Worker。
