# Room recommendation / 房间推荐

[Examples / 示例索引](../README.md) · [Architecture / 总架构](../../ARCHITECTURE.md)

## Overview / 概述

Recall a small catalog, filter by language/topic, rank by popularity, then rerank with live seat availability and latency.

从小型目录按语言与主题召回，以人气粗排，再按实时空座和延迟精排。

## Architecture / 架构流程

```mermaid
flowchart TD
  A[Query 查询] --> B[Retrieval 召回]
  B --> C[Popularity 粗排]
  C --> D[Seats and latency 精排]
  D --> E[Top 2 推荐]
```

**Reusable packages / 复用模块:** retrieval, matching, rank.

## Run / 运行

From the repository root with Go 1.24+; SQLite examples require CGO and a C compiler.

所有命令从仓库根目录运行；涉及 SQLite 的示例需要 CGO 与 C 编译器。

```sh
go run ./examples/room-recommendation
```

## Expected behavior / 预期结果

Two ranked available rooms from the fixture.

输出示例数据中两间有空座的排序房间。

## Boundaries / 能力边界

In-memory catalog and simulated live data; no booking, concurrency reservation or network call.

内存目录与模拟实时数据，不包含预约、并发锁座或网络服务。
