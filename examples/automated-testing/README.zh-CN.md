# 自动化测试编排

[English](README.md)

[示例索引](../README.zh-CN.md) · [总体架构](../../ARCHITECTURE.zh-CN.md)

## 概述

统一测试平台按代码版本展开环境矩阵、有序执行阶段，并从外部执行器收集不可变证据。阶段失败阻止后续阶段。只有已确认终态的基础设施故障可复测一次；断言失败或远端状态未知均拒绝发布。

```mermaid
flowchart TD
  A["版本与测试矩阵"] --> B["生成阶段用例"]
  B --> C["并行调用执行器"]
  C --> D["汇聚并校验证据"]
  D -->|确认故障且允许复测| B
  D -->|断言失败或未知| E["拒绝发布"]
  D -->|全部通过| F{"还有阶段？"}
  F -->|是| B
  F -->|否| G["允许放行"]
```

## 快速开始

从仓库根目录运行（Go 1.24+，SQLite 需要 CGO 和 C 编译器）：

```sh
go run ./examples/automated-testing
go run ./examples/automated-testing -transient
go run ./examples/automated-testing -regression
go run ./examples/automated-testing -outage
```

默认无故障注入并成功；`-transient` 复测一次后成功，后两条演示拒绝发布并返回非零退出码。输出包括各测试尝试、阶段汇总及证据目录。预期成功摘要：

```text
Pipeline: commit-001 (simulated runner)
unit         8/8 passed
integration  4/4 passed
e2e          2/2 passed
Rounds: 3; attempts: 14; search status: converged
Release: APPROVED
```

环境与测试阶段均为演示标签；实际检查是整数解析。可选 `-transient` 首轮注入一次 Linux 基础设施故障，只重试该用例（4 轮、15 次尝试）。失败断言阻止后续阶段；持续故障复测一次后拒绝放行。SQLite 检查点和产物保存在输出所示的临时目录，查看后可自行删除。

## 阅读顺序

- `main.go`：声明版本、阶段和环境矩阵，调用 runPipeline 并输出报告。
- `pipeline.go`：业务编排策略、Executor 与 Artifact 集成。
- `runner.go`：模拟执行器，使用本地回环 HTTP 接口。
- `pipeline_test.go`：原有四后端场景、重复执行重放、回调和超时测试。

运行原有集成验证：

```sh
go test -v ./examples/automated-testing
```

其他后端见[场景验证](../SCENARIOS.zh-CN.md)。演示不提供跨进程恢复命令；生产执行器必须具有持久账本。

## 能力边界

执行器实际校验整数解析，Linux/Windows 标签和基础设施故障为模拟；账本保存在内存。生产执行器须实现持久幂等、隔离、回调鉴权及取消协议。回调仅唤醒任务，由 Inspect 确认执行状态。未启动真实 Go Test、Pytest、Playwright、容器或部署流程。
