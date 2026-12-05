# Multi-agent review / 多智能体协作

[Examples / 示例索引](../README.md) · [Architecture / 总架构](../../ARCHITECTURE.md)

## Overview / 概述

Two deterministic review roles independently evaluate a release draft, return feedback, and repeat until both approve or limits are reached.

两个确定性审核角色独立评价发布方案，返回反馈并迭代，直到全部通过或达到搜索上限。

## Architecture / 架构流程

```mermaid
flowchart TD
  A[Draft 草案] --> B[Correctness reviewer 正确性]
  A --> C[Risk reviewer 风险]
  B --> D[Join and consensus 汇聚共识]
  C --> D
  D -->|Revise 修改| A
  D -->|Approved or limit 同意或上限| E[Outcome 结果]
```

**Reusable packages / 复用模块:** search, orchestration, workflow.

## Run / 运行

From the repository root with Go 1.24+; SQLite examples require CGO and a C compiler.

所有命令从仓库根目录运行；涉及 SQLite 的示例需要 CGO 与 C 编译器。

```sh
go test -v ./examples/multi-agent
```

## Expected behavior / 预期结果

Two rounds, four reviews, correctness and rollback feedback applied before consensus.

两轮四次审核，正确性与回滚反馈落实后达成共识。

## Boundaries / 能力边界

Rule-based roles, not actual LLM collaboration or human authorization.

规则模拟角色，不是真实 LLM 协作或人工授权。

## Additional notes / 补充说明

Two independent deterministic review roles check a draft in parallel. The
coordinator applies feedback and repeats until both approve or the bounded
search limit is reached. Failed reviews cannot silently approve. The
ordered durable receipts preserve reviewer identity and feedback.
This demonstrates collaboration and a consensus gate, not an LLM quality
benchmark or a human approval substitute. Run
`go test -v ./examples/multi-agent`.
