# 流式数据处理

[English](README.md)

[示例索引](../README.zh-CN.md) · [总体架构](../../ARCHITECTURE.zh-CN.md)

## 直接运行

从仓库根目录执行（Go 1.25+，需要 CGO 与 C 编译器）：

```sh
go run ./examples/streaming-etl
```

启动 8102 端口的 HTTP 服务，使用下方 HTTP 命令逐条提交记录。三阶段 128 条模拟记录场景通过 `go test` 执行，负载驱动位于 `pipeline_test.go`；两条路径复用同一个绑定操作。

## 概述

有界源窗口向持久化工作流投递数据，通过批量类型化 Operation 转换；三段负载共用一个 Worker 服务。

## 架构

**[在线预览架构文档](https://liangyt123.github.io/stepharbor/architecture-streaming-etl.html)** · [全部示例架构](https://liangyt123.github.io/stepharbor/architectures-zh.html)

本地重新生成（在仓库根目录执行）：`python3 scripts/generate-example-architecture.py --example streaming-etl`。生成后可在浏览器打开本地文件 `architecture/architecture.html`。在线预览对应官网最近一次成功发布的 main 版本；本地生成对应当前检出的源码。


**复用模块：** workflow, operation, batch, resource.

## 运行

在仓库根目录使用 Go 1.25+；SQLite 需要 CGO 和 C 编译器。其他存储后端参见[场景验证](../SCENARIOS.zh-CN.md)。

```sh
go test -v ./examples/streaming-etl
STEPHARBOR_SCENARIO_LOAD=1 go test -v ./examples/streaming-etl
```

三段有限负载共用同一 Worker，窗口限制待处理任务数，Operation 用批处理及估算内存预算。校验每条结果、聚合、许可释放与非阻塞背压。不是持续定速压测，也没有 Kafka 或外部仓库恰好一次写入。

## 预期结果

校验每条转换结果、精确聚合、显式背压和内存许可释放。

## 能力边界

有限合成闭环输入；没有 Kafka、数据仓库、持续定速负载或硬堆内存限制。

## 应用契约

通过 App.Use 配合 WithComponent(lifecycle.Manage(...)) 注册批处理 Operation，统一启动与关闭；业务窗口负责背压，Operation 负责批量执行及内存预算。

## HTTP

单条原始记录通过 HTTP 提交，共享有界批处理操作。结果持久化，指标仅当前进程；原有窗口化负载测试保留。

```sh
go run ./examples/streaming-etl
curl -fsS http://127.0.0.1:8102/records -H 'Content-Type: application/json' -d '{"id":"first","raw":" 21 "}'
curl -fsS http://127.0.0.1:8102/records/first
curl -fsS http://127.0.0.1:8102/metrics
go test ./examples/streaming-etl
```

Data directory: `ETL_DIR`.
