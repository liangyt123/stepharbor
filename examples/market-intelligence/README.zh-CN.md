# 新闻舆论影响分析

[English](README.md)

[示例索引](../README.zh-CN.md) · [总体架构](../../ARCHITECTURE.zh-CN.md)

## 直接运行

从仓库根目录执行（Go 1.25+，需要 CGO 与 C 编译器）：

```sh
go run ./examples/market-intelligence
```

对虚构新闻与公司关系进行三轮分析，输出影响方向、预期差和证据编号。 从 `main.go` 开始阅读；原有场景测试复用相同的业务实现。

## 概述

按决策时点将新闻映射到公司暴露关系，分三轮分析直接影响、反证与预期差。

## 架构

**[在线预览架构文档](https://liangyt123.github.io/stepharbor/architecture-market-intelligence.html)** · [全部示例架构](https://liangyt123.github.io/stepharbor/architectures-zh.html)

本地重新生成（在仓库根目录执行）：`python3 scripts/generate-example-architecture.py --example market-intelligence`。生成后可在浏览器打开本地文件 `architecture/architecture.html`。在线预览对应官网最近一次成功发布的 main 版本；本地生成对应当前检出的源码。


**复用模块：** retrieval, matching, rank, search, orchestration.

## 运行

在仓库根目录使用 Go 1.25+；SQLite 需要 CGO 和 C 编译器。其他存储后端参见[场景验证](../SCENARIOS.zh-CN.md)。

```sh
go test -v ./examples/market-intelligence
```

必须按新闻首次可得时间和公司关系已知时间过滤；同源转载去重，正反证据分别排序，定价预期与基本面影响分开。三轮九次评价；虚构正向、负向、不确定公司。真实回测需隔离未来标签窗口、控制市场与行业收益、延迟和成本；不证明预测有效性。

## 预期结果

9 次评价，虚构利好/利空/不确定案例，同源去重并排除未来证据。

## 能力边界

合成数据与启发式评分，不是校准后的预测、实时行情或真实历史回测。

## HTTP

启动初始化数据库，HTTP 请求触发任务，结果持久化。保留原有模拟业务及场景测试。

```sh
go run ./examples/market-intelligence
curl -fsS http://127.0.0.1:8100/analyses -H 'Content-Type: application/json' -d '{"id":"first"}'
curl -fsS http://127.0.0.1:8100/analyses/first
go test ./examples/market-intelligence
```

Data directory: `MARKET_DIR`.
