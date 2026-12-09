# 多智能体协作

[English](README.md)

[示例索引](../README.zh-CN.md) · [总体架构](../../ARCHITECTURE.zh-CN.md)

## 直接运行

从仓库根目录执行（Go 1.25+，需要 CGO 与 C 编译器）：

```sh
go run ./examples/multi-agent
```

规则审核者提出测试与回滚要求；修订方案在两轮达到共识。 从 `main.go` 开始阅读；原有场景测试复用相同的业务实现。

## 概述

两个确定性审核角色独立评价发布方案，返回反馈并迭代，直到全部通过或达到搜索上限。

## 架构

**[在线预览架构文档](https://liangyt123.github.io/stepharbor/architecture-multi-agent.html)** · [全部示例架构](https://liangyt123.github.io/stepharbor/architectures-zh.html)

本地重新生成（在仓库根目录执行）：`python3 scripts/generate-example-architecture.py --example multi-agent`。生成后可在浏览器打开本地文件 `architecture/architecture.html`。在线预览对应官网最近一次成功发布的 main 版本；本地生成对应当前检出的源码。


**复用模块：** search, orchestration, workflow.

## 运行

在仓库根目录使用 Go 1.25+；SQLite 需要 CGO 和 C 编译器。其他存储后端参见[场景验证](../SCENARIOS.zh-CN.md)。

```sh
go test -v ./examples/multi-agent
```

两个规则审核者分别要求测试与回滚；失败或取消不能静默通过。两轮四次审核保留反馈。四后端测试。不是实际 LLM 协作或人工发布授权。

## 预期结果

两轮四次审核，正确性与回滚反馈落实后达成共识。

## 能力边界

规则模拟角色，不是真实 LLM 协作或人工授权。

## HTTP 服务

启动只初始化存储和注册工作流，不主动提交任务。原命令行自动运行场景改为 HTTP 请求触发，保留底层场景测试。环境变量 AGENT_REVIEW_DIR 指定持久目录。

```sh
go run ./examples/multi-agent
curl -fsS http://127.0.0.1:8098/reviews -H 'Content-Type: application/json' -d '{"id":"first","draft":"release plan"}'
curl -fsS http://127.0.0.1:8098/reviews/first
go test ./examples/multi-agent
```
