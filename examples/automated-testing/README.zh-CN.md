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

## 运行

```sh
go test -v ./examples/automated-testing
```

其他后端使用[场景验证](../SCENARIOS.zh-CN.md)中指定的临时测试服务。

## 实现

- `platform.go`：领域类型、矩阵展开、阶段门禁、有界复测、Executor 与 Artifact 集成。
- `platform_test.go`：实际 HTTP 客户端及可信本地执行器、四后端场景、重复执行重放、回调和超时检查。

Search 与 Workflow 负责编排，Worker 与 ChildStore 负责执行及持久汇聚；不再保留旧版 Harness 或额外测试调度器。验证绿矩阵七次、阻断矩阵四次、持续故障两次（每后端十三条唯一远端记录）。

## 能力边界

执行器实际校验整数解析，Linux/Windows 标签和基础设施故障为模拟；账本保存在内存。生产执行器须实现持久幂等、隔离、回调鉴权及取消协议。回调仅唤醒任务，由 Inspect 确认执行状态。未启动真实 Go Test、Pytest、Playwright、容器或部署流程。
