# 模型训练调度

[English](README.md)

[示例索引](../README.zh-CN.md) · [总体架构](../../ARCHITECTURE.zh-CN.md)

## 概述

四个模拟异步训练任务持久化回调等待；加权资源预算允许估算 8 GiB 容量内同时运行两个 4 GiB 任务。

## 架构

```mermaid
flowchart TD
  N0["提交训练"]
  N1["持久等待"]
  N2["加权资源准入"]
  N3["模拟执行与产物"]
  N4["回调与结果"]
  N0 --> N1
  N1 --> N2
  N2 --> N3
  N3 --> N4
```

**复用模块：** workflow.Async, resource, artifact, queue.Events.

## 运行

在仓库根目录使用 Go 1.24+；SQLite 需要 CGO 和 C 编译器。其他存储后端参见[场景验证](../SCENARIOS.zh-CN.md)。

```sh
go test -v ./examples/model-training
```

四个模拟任务先持久等待，再以估算 8 GiB 容量并发两个 4 GiB 任务，校验重复回调、许可释放、产物与最佳模拟损失。执行服务在内存保存请求；无真实 GPU、分布式资源分配或外部持久账本。

## 预期结果

验证稳定提交 key、重复回调、许可释放、Artifact 校验与最佳模拟损失。

## 能力边界

本地内存模拟执行器与估算资源单位；没有实际 GPU 分配或持久化外部执行账本。
