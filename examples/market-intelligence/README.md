# Market intelligence / 新闻舆论影响分析

[Examples / 示例索引](../README.md) · [Architecture / 总架构](../../ARCHITECTURE.md)

## Overview / 概述

Map point-in-time news to company exposures, evaluate direct transmission, opposing evidence and pricing context in three rounds.

按决策时点将新闻映射到公司暴露关系，分三轮分析直接影响、反证与预期差。

## Architecture / 架构流程

```mermaid
flowchart TD
  A[Event and cutoff 事件与时间点] --> B[Retrieval and matching 关联召回]
  B --> C[Mechanism 影响传导]
  C --> D[Counterevidence 反证]
  D --> E[Pricing context 预期差]
  E --> F[Report 结构化报告]
```

**Reusable packages / 复用模块:** retrieval, matching, rank, search, orchestration.

## Run / 运行

From the repository root with Go 1.24+; SQLite examples require CGO and a C compiler.

所有命令从仓库根目录运行；涉及 SQLite 的示例需要 CGO 与 C 编译器。

```sh
go test -v ./examples/market-intelligence
```

## Expected behavior / 预期结果

Nine evaluations, fictional positive/negative/uncertain cases, syndicated-source deduplication and future-evidence exclusion.

9 次评价，虚构利好/利空/不确定案例，同源去重并排除未来证据。

## Boundaries / 能力边界

Synthetic ordinal heuristic, not a calibrated prediction, live feed, or real historical backtest.

合成数据与启发式评分，不是校准后的预测、实时行情或真实历史回测。

## Additional notes / 补充说明

A synthetic news event is mapped to affected company exposures using
retrieval and matching. The generic durable search drives three parallel
evidence rounds: direct transmission, alternative explanations/counter
evidence, and whether the event was anticipated. Rank bounds evidence
selection. No engine, worker or database implementation is added.

Run: `go test -v ./examples/market-intelligence`.

This is a deterministic demonstration, not an investment model. Company
symbols and reports are fictional. Signed ordinal evidence and direction
labels are heuristics, not return forecasts, probabilities or trading
recommendations. There is no live news provider or market feed. Both
publication and first-available timestamps must precede the decision
cutoff. Source families deduplicate syndicated reports; opposing evidence
is selected separately. Pricing context is intentionally separate from
fundamental impact. A missing or failed stage must not manufacture a
positive or negative conclusion.

A production adapter must preserve immutable, versioned point-in-time
news, company exposures, source provenance and observed market data.
Historical evaluation must use a later label window isolated from the
analysis inputs and account for market/industry returns, latency, costs
and selection bias. The included synthetic validation cannot establish
predictive accuracy or alpha.
