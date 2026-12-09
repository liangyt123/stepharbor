# 自动性能优化

[English](README.md)

[示例索引](../README.zh-CN.md) · [总体架构](../../ARCHITECTURE.zh-CN.md)

## 直接运行

从仓库根目录执行（Go 1.25+，需要 CGO 与 C 编译器）：

```sh
go run ./examples/auto-optimizer
```

在相同的 48 任务 SQLite 负载下实测五组配置，输出吞吐量与本次最优配置，不代表生产 SLA。 从 `main.go` 开始阅读；原有场景测试复用相同的业务实现。

## 概述

两轮搜索依次实测五组 SQLite 工作流配置，对比 Auto、Latency、Throughput 并探索并发数。

## 架构

**自动生成架构文档：** 在仓库根目录执行 `python3 scripts/generate-example-architecture.py --example auto-optimizer`，打开本示例的 `architecture/architecture.html`。官网示例架构入口发布相同生成结果；不再维护手工图。


**复用模块：** workflow, worker, search, rank.

## 运行

在仓库根目录使用 Go 1.25+；SQLite 需要 CGO 和 C 编译器。其他存储后端参见[场景验证](../SCENARIOS.zh-CN.md)。

```sh
go test -v ./examples/auto-optimizer
```

两轮五组 SQLite 试验，每组 48 个任务。比较 Auto、Latency、Throughput，再探索并发度。逐一校验输出；单轮观测不能证明生产最优。观测延迟包含轮询与顺序收集，仅为上界；不修改代码、不保证 RSS。

## 预期结果

每组验证 48 个结果并报告实测吞吐量最高的候选配置。

## 能力边界

小规模闭环负载；观测结果延迟是上界；不证明生产最优或 RSS 硬上限。

## HTTP

启动初始化数据库，HTTP 请求触发任务，结果持久化。保留原有模拟业务及场景测试。

```sh
go run ./examples/auto-optimizer
curl -fsS http://127.0.0.1:8101/optimizations -H 'Content-Type: application/json' -d '{"id":"first"}'
curl -fsS http://127.0.0.1:8101/optimizations/first
go test ./examples/auto-optimizer
```

Data directory: `OPTIMIZER_DIR`.
