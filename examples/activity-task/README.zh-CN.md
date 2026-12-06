# 活动任务

[English](README.md)

[示例索引](../README.zh-CN.md) · [总体架构](../../ARCHITECTURE.zh-CN.md)

## 概述

持久化工作流检查目标，达标后用分组事务 Effect 发放 100 积分，以活动与参与者的组合主键保证重复请求不重复发放。

## 架构

```mermaid
flowchart TD
  N0["入队"]
  N1["检查进度"]
  N2["达标后分组写入积分"]
  N3["事务提交"]
  N0 --> N1
  N1 --> N2
  N2 --> N3
```

**复用模块：** workflow, worker, queue/gorm, grouped effects.

## 运行

在仓库根目录使用 Go 1.24+；SQLite 需要 CGO 和 C 编译器。其他存储后端参见[场景验证](../SCENARIOS.zh-CN.md)。

```sh
go run ./examples/activity-task
go test -v ./examples/activity-task
```

未达标直接结束；达标后使用 GroupedEffect 写入积分，活动和参与者组合主键确保同一奖励不重复。临时 SQLite CLI 会自动清理。

## 预期结果

Lin 获得一次积分；Sam 未达标。重复请求由场景测试覆盖。

## 能力边界

CLI 使用临时 SQLite；集成测试覆盖 SQL 后端；真实活动数据由应用提供。

