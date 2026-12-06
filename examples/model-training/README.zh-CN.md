# 模型训练调度

[English](README.md)

[示例索引](../README.zh-CN.md) · [总体架构](../../ARCHITECTURE.zh-CN.md)

## 直接运行

从仓库根目录执行（Go 1.24+，需要 CGO 与 C 编译器）：

```sh
go run ./examples/model-training
```

提交四组模拟训练配置，在估算 8 GiB 容量下准入，利用持久回调等待并选择最优模型 c；无需真实 GPU，查看后可删除输出所示的产物目录。 从 `main.go` 开始阅读；原有场景测试复用相同的业务实现。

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

模拟服务实现 `executor.Executor`，与自动化测试及科学发现共用外部执行契约。稳定执行 ID 与不可变 Spec 防止重复提交；完成时保存报告产物并发送一次唤醒回调；重复回调由场景测试模拟。流程通过 Inspect 确认结果，不信任回调中的结论。模拟器不提供真实远端取消或持久执行账本。

## 应用契约

应用通过 Bind、SubmitBatch、Signal、Await 连接训练计划；同批配置共享截止时间。模拟器任务使用独立取消作用域，退出前等待其结束。

`training.go` 定义业务计划，`main.go` 展示提交和结果，`simulator.go` 独立承载模拟执行器与资源模拟，`finish.go` 定义完成协议。
