# 房间推荐

[English](README.md)

[示例索引](../README.zh-CN.md) · [总体架构](../../ARCHITECTURE.zh-CN.md)

## 概述

从小型目录按语言与主题召回，以人气粗排，再按实时空座和延迟精排。

## 架构

```mermaid
flowchart TD
  N0["查询"]
  N1["分页召回与过滤"]
  N2["人气粗排"]
  N3["空座与延迟精排"]
  N4["Top 2"]
  N0 --> N1
  N1 --> N2
  N2 --> N3
  N3 --> N4
```

**复用模块：** retrieval, matching, rank.

## 运行

在仓库根目录使用 Go 1.24+；SQLite 需要 CGO 和 C 编译器。其他存储后端参见[场景验证](../SCENARIOS.zh-CN.md)。

```sh
go run ./examples/room-recommendation
```

按语言与主题过滤，召回三个候选；排除无空座的 Go Lounge，按延迟调整分数。输出 Go Workshop 与 Go Clinic。

## 预期结果

输出示例数据中两间有空座的排序房间。

## 能力边界

内存目录与模拟实时数据，不包含预约、并发锁座或网络服务。

