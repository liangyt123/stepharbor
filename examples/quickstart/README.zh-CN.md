# 快速开始

[English](README.md)

[示例索引](../README.zh-CN.md) · [总体架构](../../ARCHITECTURE.zh-CN.md)

## 概述

[流程定义](main.go)用 `Flow` 列出步骤，用 `To` 声明允许的分支。处理函数清理输入后选择目标，`RunFlow` 通过临时 SQLite 执行持久流程。

## 架构

**[在线预览架构文档](https://liangyt123.github.io/stepharbor/architecture-quickstart.html)** · [全部示例架构](https://liangyt123.github.io/stepharbor/architectures-zh.html)

本地重新生成（在仓库根目录执行）：`python3 scripts/generate-example-architecture.py --example quickstart`。生成后可在浏览器打开本地文件 `architecture/architecture.html`。在线预览对应官网最近一次成功发布的 main 版本；本地生成对应当前检出的源码。


**复用模块：** workflow.

## 运行

在仓库根目录使用 Go 1.25+；SQLite 需要 CGO 和 C 编译器。其他存储后端参见[场景验证](../SCENARIOS.zh-CN.md)。

```sh
go run ./examples/quickstart
```

通过公开 Application API 执行，不需要手动循环调用 Plan.Execute。

## 预期结果

输出 `Hello, StepHarbor!`；空输入分支由测试验证。

## 能力边界

RunFlow 管理持久化 Worker 和应用生命周期。


## 持久任务入门

运行 `go run ./examples/quickstart/task`，输出 `Result: 42`。此入口用同一公开 Application API 执行单任务；详见[应用指南](../../docs/APPLICATION.zh-CN.md)。

## 顺序工作流入门

运行 `go run ./examples/quickstart/pipeline`，使用 `workflow.Flow` + `workflow.Compute` 声明两个可共享检查点的确定性转换，并通过 `stepharbor.RunFlow` 执行，输出 `Hello, StepHarbor!`。
