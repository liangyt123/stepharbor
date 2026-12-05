# Auto optimizer / 自动性能优化

[Examples / 示例索引](../README.md) · [Architecture / 总架构](../../ARCHITECTURE.md)

## Overview / 概述

Run five sequential real SQLite workflow trials in two search rounds; compare Auto, Latency and Throughput and explore concurrency.

两轮搜索依次实测五组 SQLite 工作流配置，对比 Auto、Latency、Throughput 并探索并发数。

## Architecture / 架构流程

```mermaid
flowchart TD
  A[Config candidates 配置候选] --> B[Isolated trial 独立试验]
  B --> C[Validate results 正确性校验]
  C --> D[Rank throughput 吞吐排序]
  D --> E{Round limit 轮次上限}
  E -->|Continue 继续| A
  E -->|Stop 结束| F[Observed winner 实测最优]
```

**Reusable packages / 复用模块:** workflow, worker, search, rank.

## Run / 运行

From the repository root with Go 1.24+; SQLite examples require CGO and a C compiler.

所有命令从仓库根目录运行；涉及 SQLite 的示例需要 CGO 与 C 编译器。

```sh
go test -v ./examples/auto-optimizer
```

## Expected behavior / 预期结果

Verify all 48 results per trial and report the observed throughput winner.

每组验证 48 个结果并报告实测吞吐量最高的候选配置。

## Boundaries / 能力边界

Small closed-loop burst; observed result latency is an upper bound; no RSS hard limit or production-optimal claim.

小规模闭环负载；观测结果延迟是上界；不证明生产最优或 RSS 硬上限。

## Additional notes / 补充说明

Real, sequential SQLite workflow bursts compare Auto, Latency and Throughput
profiles, then explore a higher concurrency for the observed winner.
The existing Search plan controls candidate budget and selects by measured
throughput using Rank. Each candidate has a disposable isolated queue.
The workload checks every result; no code is modified and no performance
threshold is asserted. Small CI samples, sequential result observation,
runner noise and queue prefill mean these are not production tuning advice.
No hard RSS or latency optimization is claimed. Run
`go test -v ./examples/auto-optimizer`.
