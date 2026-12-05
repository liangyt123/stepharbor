# 语音匹配

[English](README.md)

[示例索引](../README.zh-CN.md) · [总体架构](../../ARCHITECTURE.zh-CN.md)

## 概述

过滤不可用、语言不互补及双向拉黑的候选人，选择等待时间最长的兼容对象。

## 架构

```mermaid
flowchart TD
  N0["请求"]
  N1["双向语言与黑名单过滤"]
  N2["等待时间排序"]
  N3["匹配对象"]
  N0 --> N1
  N1 --> N2
  N2 --> N3
```

**复用模块：** matching, rank.

## 运行

在仓库根目录使用 Go 1.24+；SQLite 需要 CGO 和 C 编译器。其他存储后端参见[场景验证](../SCENARIOS.zh-CN.md)。

```sh
go run ./examples/voice-matching
```

选择可用且语言互补、双方未拉黑的最长等待者；示例选择 Riley。真实座位预留见语音房示例。

## 预期结果

示例中 Lin 与 Riley 匹配。

## 能力边界

只做候选选择，不负责持久化配对、音频传输或会话生命周期。

