# 智能体执行框架

**[在线预览架构文档](https://liangyt123.github.io/stepharbor/architecture-agent-harness.html)** · [全部示例架构](https://liangyt123.github.io/stepharbor/architectures-zh.html)

本地重新生成（在仓库根目录执行）：`python3 scripts/generate-example-architecture.py --example agent-harness`。生成后可在浏览器打开本地文件 `architecture/architecture.html`。在线预览对应官网最近一次成功发布的 main 版本；本地生成对应当前检出的源码。

[English](README.md) · [示例索引](../README.zh-CN.md) · [Harness 插件](../../plugins/harness/README.md)

## 一条命令体验

在仓库根目录运行，需要 Go 1.25+、CGO、C 编译器、Bash 和 Python 3（推荐 Linux/WSL）：

```sh
bash examples/agent-harness/demo.sh yes "分析 Go Worker 调度"
bash examples/agent-harness/demo.sh no
```

脚本每次只编译一次，在独立临时 SQLite 数据库提交模拟任务，
等待审批请求后停止 Worker，通过新 App 提交模拟审批决定，再由另一个
App 等待并校验持久化结果。批准应得到 `completed` 和两条工具输出；
拒绝应得到 `denied` 和一条工具输出。
退出时清理临时数据，不使用你已有的 AGENT_DB，不会实际对外发布，
不需要模型 API Key。CI 与本地使用同一个演示脚本。

## 最简应用层调用

一次性任务直接组合 [harness.Build](../../plugins/harness/README.md)
与 [stepharbor.RunFlow](../../docs/APPLICATION.md)：

```go
plan, err := harness.Build(harness.Config{
    Name: "research", Version: "1",
    Model: model, Tool: tool,
    Tools: map[string]bool{"lookup": false},
    Ask: requestApproval, ApprovalTimeout: time.Minute,
})
if err != nil {
    return err
}
result, err := stepharbor.RunFlow(ctx, config, plan, id,
    harness.AgentState{Task: task, MaxTurns: 8})
```

这是接口组合片段，不是独立可运行程序。调用方提供模型、工具实现、
审批回调和存储配置；本片段只允许模型选择 lookup 或 answer。
循环、检查点、调度、恢复由框架负责。实际 CLI 使用 Open、Bind、Start、
Submit、Signal、Await、Close，不再直接操作队列或 Worker。

## 执行流程


通用 Harness 负责工具权限、逻辑轮次和审批等待。本例只提供确定性模拟模型及
SQL/Redis 工具回执。回执是模拟副作用的全部，不代表任意外部 API 的 exactly-once 保证。

## 可选：引用 DeepSeek 插件

已验证的 DeepSeek 只读 Host 同样实现 harness.Tool。
参考[配置和真实集成测试](../../plugins/harness/deepseek/INTEGRATION.md)，
通过 Profile 引用经过审核的兼容工具，无须为每个插件编写独立 Go Adapter。
真实 LLM 驱动示例及完整 Context/Session 尚未实现，默认演示仍为确定性模拟。

## 进阶：手动审批与跨进程恢复

使用新数据库（默认 agent-v2.db），两个终端设置相同 AGENT_DB。
先提交完成单进程初始化，再启动 Worker。每条命令均启动绑定的 App，
可能处理待执行任务；审批日志可能出现在 enqueue 或 serve，job 是物理 ID，
CLI 始终使用原逻辑 ID：

```sh
go run ./examples/agent-harness enqueue demo-1 "Research Go worker scheduling"
go run ./examples/agent-harness serve
```

在第二个终端使用该任务打印的审批 key：

```sh
go run ./examples/agent-harness approve demo-1 YOUR_KEY yes
go run ./examples/agent-harness result demo-1
```

等待终态结果；停止并重启 serve，使用同一数据库即可恢复。
新任务使用新 ID，提交结果不确定时用原 ID 核对。
版本 2 使用 Handle 的隔离物理 ID 和默认队列表，不恢复旧版原始 ID 任务；
不删除或迁移历史数据库。模拟 SQL 工具回执仍由业务拥有。
生产环境应独立执行 DDL；该 CLI 是本地可信操作入口，不是公开鉴权服务。

## 验证

```sh
go test -v -run TestAgentHarnessScenario ./examples/agent-harness
STEPHARBOR_SCENARIO_LOAD=1 go test -v -run TestAgentHarnessScenario ./examples/agent-harness
```

集成测试覆盖审批、拒绝、超时、重启、回执重复及响应丢失。
SQLite 默认可运行，其他存储后端见[场景验证](../SCENARIOS.zh-CN.md)。
逻辑轮次限制不是 token、费用或模型实际请求次数预算。
