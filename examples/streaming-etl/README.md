# Streaming ETL / 流式数据处理

[Examples / 示例索引](../README.md) · [Architecture / 总架构](../../ARCHITECTURE.md)

## Overview / 概述

A bounded source window feeds a persistent workflow and batched typed Operation. Three load phases share one worker service.

有界源窗口向持久化工作流投递数据，通过批量类型化 Operation 转换；三段负载共用一个 Worker 服务。

## Architecture / 架构流程

```mermaid
flowchart TD
  A[Bounded source 有界输入] --> B[Durable queue 持久队列]
  B --> C[Batch operation 批处理]
  C --> D[Validate and transform 清洗转换]
  D --> E[Result sink 结果]
  E -->|Admission window 准入窗口| A
```

**Reusable packages / 复用模块:** workflow, operation, batch, resource.

## Run / 运行

From the repository root with Go 1.24+; SQLite examples require CGO and a C compiler.

所有命令从仓库根目录运行；涉及 SQLite 的示例需要 CGO 与 C 编译器。

```sh
go test -v ./examples/streaming-etl
STEPHARBOR_SCENARIO_LOAD=1 go test -v ./examples/streaming-etl
```

## Expected behavior / 预期结果

Check every transformed row, exact aggregate, explicit backpressure and released memory permits.

校验每条转换结果、精确聚合、显式背压和内存许可释放。

## Boundaries / 能力边界

Finite synthetic closed-loop input; no Kafka, warehouse, continuous paced workload or hard heap cap.

有限合成闭环输入；没有 Kafka、数据仓库、持续定速负载或硬堆内存限制。

## Additional notes / 补充说明

Bounded source windows feed a durable workflow using an Operation with
typed batching and an estimated-memory admission budget. It processes
low/high/recovery bursts without restarting the worker, checks every output
and exact aggregate, and tests explicit nonblocking backpressure. No
external Kafka or warehouse is required. The source is synthetic; this
is a finite closed-loop load, not an indefinite paced stream or an RSS
benchmark. The durable queue results are the demonstration sink, not an
exactly-once external sink contract.
Run `go test -v ./examples/streaming-etl` or set
STEPHARBOR_SCENARIO_LOAD=1 for the larger burst.
