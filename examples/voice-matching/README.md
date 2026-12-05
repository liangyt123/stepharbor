# Voice matching / 语音匹配

[Examples / 示例索引](../README.md) · [Architecture / 总架构](../../ARCHITECTURE.md)

## Overview / 概述

Choose the longest-waiting available speaker whose requested languages and blocklists are mutually compatible.

过滤不可用、语言不互补及双向拉黑的候选人，选择等待时间最长的兼容对象。

## Architecture / 架构流程

```mermaid
flowchart TD
  A[Requester 请求方] --> B[Recall 候选]
  B --> C[Mutual preferences 双向过滤]
  C --> D[Waiting time 排序]
  D --> E[Partner 匹配对象]
```

**Reusable packages / 复用模块:** matching, rank.

## Run / 运行

From the repository root with Go 1.24+; SQLite examples require CGO and a C compiler.

所有命令从仓库根目录运行；涉及 SQLite 的示例需要 CGO 与 C 编译器。

```sh
go run ./examples/voice-matching
```

## Expected behavior / 预期结果

Lin matches with Riley in the demo.

示例中 Lin 与 Riley 匹配。

## Boundaries / 能力边界

Selection only; not durable reservation, audio transport or session management.

只做候选选择，不负责持久化配对、音频传输或会话生命周期。
