# Deep research / 递归深度研究

[Examples / 示例索引](../README.md) · [Architecture / 总架构](../../ARCHITECTURE.md)

## Overview / 概述

A bounded root creates two recursive subquestions, each creating two leaves; a single recursive child worker must finish without blocking on joins.

根任务拆分两个子问题，每个子问题再拆成两个叶子；仅一个递归子 Worker 也必须能完成，不能阻塞等待自己的子任务。

## Architecture / 架构流程

```mermaid
flowchart TD
  A[Root 根问题] --> B[Subquestion A 子问题]
  A --> C[Subquestion B 子问题]
  B --> D[Leaf A1]
  B --> E[Leaf A2]
  C --> F[Leaf B1]
  C --> G[Leaf B2]
  D --> H[Join A]
  E --> H
  F --> I[Join B]
  G --> I
  H --> J[Root report 根报告]
  I --> J
```

**Reusable packages / 复用模块:** workflow, orchestration, ChildStore.

## Run / 运行

From the repository root with Go 1.24+; SQLite examples require CGO and a C compiler.

所有命令从仓库根目录运行；涉及 SQLite 的示例需要 CGO 与 C 编译器。

```sh
go test -v ./examples/deep-research
```

## Expected behavior / 预期结果

Depth two, four ordered leaves and recreated plan after initial spawn.

深度 2、四个有序叶子，首次 Spawn 后重建 Plan。

## Boundaries / 能力边界

Fixed depth and synthetic evidence; recursive cancellation and hierarchical budget propagation are not implemented.

固定深度和模拟证据；未实现递归取消及层级预算传递。

## Additional notes / 补充说明

A root decomposes into two subquestions, each spawning two evidence leaves.
The recursive child workflow uses the same join-aware store as its leaf
jobs, with a single worker. Durable waits must release execution capacity
or the tree cannot finish. The root plan is recreated after the first spawn.
Tests check complete, ordered lineage on SQLite, PostgreSQL, MySQL and Redis.
Depth is explicitly bounded; recursive cancellation and shared budget
propagation are not claimed. No live model or web retrieval is used.
Run `go test -v ./examples/deep-research`.
