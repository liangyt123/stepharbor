# 科学发现

[English](README.md)

[示例索引](../README.zh-CN.md) · [总体架构](../../ARCHITECTURE.zh-CN.md)

## 直接运行

从仓库根目录执行（Go 1.25+，需要 CGO 与 C 编译器）：

```sh
go run ./examples/scientific-discovery
```

四轮、十次有预算的模拟实验，最后独立复现；输出最优参数 7、分数 0 和证据目录，查看后可自行删除目录。 从 `main.go` 开始阅读；原有场景测试复用相同的业务实现。

## 概述

单轮并行实验与四轮自适应搜索，复用 Rank、Budget、HTTP Executor 与不可变 Artifact。

## 架构

**[在线预览架构文档](https://liangyt123.github.io/stepharbor/architecture-scientific-discovery.html)** · [全部示例架构](https://liangyt123.github.io/stepharbor/architectures-zh.html)

本地重新生成（在仓库根目录执行）：`python3 scripts/generate-example-architecture.py --example scientific-discovery`。生成后可在浏览器打开本地文件 `architecture/architecture.html`。在线预览对应官网最近一次成功发布的 main 版本；本地生成对应当前检出的源码。


**复用模块：** search, orchestration, rank, budget, executor, artifact.

## 运行

在仓库根目录使用 Go 1.25+；SQLite 需要 CGO 和 C 编译器。其他存储后端参见[场景验证](../SCENARIOS.zh-CN.md)。

```sh
go test -v ./examples/scientific-discovery
```

单轮和多轮测试覆盖 SQLite、PostgreSQL、MySQL、单实例 Redis。四轮十次实验目标参数 7；HTTP 执行器与 SQLite 执行账本、不可变文件产物集成。重放已结算实验不能重复发起。WaitAll 等待全部终态；WaitAny、WaitFirstSuccess、WaitQuorum 使用 Decision 冻结提前决策，Results 仍需全部终态。Scope.Cancel 仅取消直接子任务，撤销 fence 不等于停止远程执行。ReleaseGroup 要求父任务完成且直接子任务终态，SQL 保留结果行；Redis 将仍存活的完成子任务结果转回普通结果哈希。需停止读取者后显式释放，不递归回收账本与产物。SQL 子任务合批上限 32 项、1 MiB；Redis pipeline 64 项、1 MiB，每个脚本独立原子。使用专用 ChildStore 与专用 kind；普通 Worker 不应领取子任务。重试使用稳定执行 ID，未知远端状态保留预算待对账。

## 预期结果

多轮场景：10 次实验、最优参数 7、误差 0，重放不重复结算。

## 能力边界

确定性本地执行器；重复实验不等于独立科学证明；无真实 GPU 或模型。

## 专项验证

```sh
STEPHARBOR_SCENARIO_LOAD=1 go test -v ./examples/scientific-discovery
go test -v -run TestScientificMultiroundScenario ./examples/scientific-discovery
go test -v -run TestScientificExecutorScenario ./examples/scientific-discovery
```

详细契约见[外部执行](../../plugins/executor/README.zh-CN.md)、[累计预算](../../src/budget/README.zh-CN.md)与[迭代搜索](../../src/search/README.zh-CN.md)。

## 统一搜索路径

单轮 10/100/1,000 候选负载与多轮外部执行场景统一使用 `search.Build`。负载测试复用同一后端参数化实现，派生后重建 Plan。单轮仍执行纯目标函数，不是 HTTP 执行器压测。Search 引入候选记录和检查点，应使用相同新工作负载进行性能比较。

命令行入口使用 `stepharbor.RunSearch` 执行有界搜索，集成测试独立验证多后端与故障场景。

`main.go` 展示科研预算与 RunSearch；`research.go` 定义业务决策；`demo_provider.go` 装配模拟 HTTP 执行器与产物存储，`runner.go` 实现模拟服务。

## HTTP 服务

启动只初始化存储和注册工作流，不主动提交任务。原命令行自动运行场景改为 HTTP 请求触发，保留底层场景测试。环境变量 SCIENCE_DIR 指定持久目录。

```sh
go run ./examples/scientific-discovery
curl -fsS http://127.0.0.1:8099/investigations -H 'Content-Type: application/json' -d '{"id":"first"}'
curl -fsS http://127.0.0.1:8099/investigations/first
go test ./examples/scientific-discovery
```

### Search + DAG 核验

Search 收敛后，POST /investigations/{id}/verification 创建封闭的核验 DAG，同路径 GET 查询结果。各成功实验的不可变证据并行校验，再由一个多父节点核对目标函数、实际排名及已有复现结果。不会额外消耗实验预算，也不是独立科学证明。保留 Search 的部分失败容错；重复 POST 对同一不可变研究结果幂等。
