# Activity task / 活动任务

[Examples / 示例索引](../README.md) · [Architecture / 总架构](../../ARCHITECTURE.md)

## Overview / 概述

A durable workflow checks a goal and grants 100 points using a grouped transactional effect with a unique activity/participant key.

持久化工作流检查目标，达标后用分组事务 Effect 发放 100 积分，以活动与参与者的组合主键保证重复请求不重复发放。

## Architecture / 架构流程

```mermaid
flowchart TD
  A[Durable task 持久任务] --> B[Check progress 检查进度]
  B -->|Not met 未达标| C[Complete 结束]
  B -->|Met 达标| D[Grouped award effect 批量业务写入]
  D --> E[Fenced commit 原子提交]
```

**Reusable packages / 复用模块:** workflow, worker, queue/gorm, grouped effects.

## Run / 运行

From the repository root with Go 1.24+; SQLite examples require CGO and a C compiler.

所有命令从仓库根目录运行；涉及 SQLite 的示例需要 CGO 与 C 编译器。

```sh
go run ./examples/activity-task
go test -v ./examples/activity-task
```

## Expected behavior / 预期结果

Lin receives one award even with two requests; Sam does not meet the goal.

Lin 两次请求只获得一次积分；Sam 未达标。

## Boundaries / 能力边界

SQLite CLI; integration tests cover SQL backends; real activity tracking is application-owned.

CLI 使用临时 SQLite；集成测试覆盖 SQL 后端；真实活动数据由应用提供。
