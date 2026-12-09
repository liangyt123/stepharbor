# 递归深度研究

[English](README.md)

[示例索引](../README.zh-CN.md) · [总体架构](../../ARCHITECTURE.zh-CN.md)

## 直接运行

从仓库根目录执行（Go 1.25+，需要 CGO 与 C 编译器）：

```sh
go run ./examples/deep-research
```

启动 8097 端口的 HTTP 服务；提交深度为 2 的请求后可查询四个示意叶子主题与汇总。运行代码从 `main.go` 与 `dag.go` 开始阅读；递归任务树是独立回归场景。

## 概述

递归树回归场景中，根任务拆分两个子问题，每个子问题再拆成两个叶子；仅一个递归子 Worker 也必须能完成，不能阻塞等待自己的子任务。

## 架构

**[在线预览架构文档](https://liangyt123.github.io/stepharbor/architecture-deep-research.html)** · [全部示例架构](https://liangyt123.github.io/stepharbor/architectures-zh.html)

本地重新生成（在仓库根目录执行）：`python3 scripts/generate-example-architecture.py --example deep-research`。生成后可在浏览器打开本地文件 `architecture/architecture.html`。在线预览对应官网最近一次成功发布的 main 版本；本地生成对应当前检出的源码。


**复用模块：** workflow, orchestration, ChildStore.

## 运行

在仓库根目录使用 Go 1.25+；SQLite 需要 CGO 和 C 编译器。其他存储后端参见[场景验证](../SCENARIOS.zh-CN.md)。

```sh
go test -v ./examples/deep-research
```

固定深度 2，每层二分，四个有序叶子。首次 Spawn 后重建 Plan。只有一个递归子 Worker，父任务等待必须释放执行容量。四种后端验证；没有真实检索或模型；本例未演示递归取消。

## 预期结果

深度 2、四个有序叶子，首次 Spawn 后重建 Plan。

## 能力边界

固定深度和模拟证据；本例未演示递归取消及层级预算传递。

递归工作流复用 Search 所使用的 `orchestration.SpawnWait` 类型化派生辅助接口，仅提供子问题与证据谱系校验策略。

回归场景使用 `stepharbor.RunTree` 管理绑定、启动、等待和关闭；递归策略位于 `research_test.go`。HTTP 入口使用 `BindDAG`。

## HTTP 服务

启动只初始化存储和注册工作流，不主动提交任务。原命令行自动运行场景改为 HTTP 请求触发，保留底层场景测试。环境变量 RESEARCH_DIR 指定持久目录。

```sh
go run ./examples/deep-research
curl -fsS http://127.0.0.1:8097/researches -H 'Content-Type: application/json' -d '{"id":"first","depth":2}'
curl -fsS http://127.0.0.1:8097/researches/first
go test ./examples/deep-research
```

### DAG 服务

HTTP 入口现使用独立 DAG：共享上下文节点供所有叶子问题复用，子问题按依赖顺序汇总证据，根节点保持原有结果结构。请求身份和图准入在同一 SQL 事务提交。保留原递归任务树场景测试。旧版 HTTP 树任务记录不会自动迁移，请使用新的 RESEARCH_DIR。
