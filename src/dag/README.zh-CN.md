# 独立持久化 DAG

[English](README.md) · [架构](../../ARCHITECTURE.zh-CN.md) · [应用 API](../../docs/APPLICATION.zh-CN.md)

DAG 连接多个 Workflow 实例，复用现有 Worker 和 Queue 管理租约、重试和持久结果。

## 使用方式

初始化 app、绑定计划后启动；以下片段省略导入和部分错误处理。

```go
type Task = dag.Task[int, int]
child, err := workflow.Flow(record.RecordOptions{}, "node", "1", func(t Task) int { return t.Input },
    workflow.Compute("sum", func(_ context.Context, t Task) (Task, error) {
        for _, p := range t.Parents {
            t.Input += p.Value
        }
        return t, nil
    }))
// Check err before binding.
h, err := stepharbor.BindDAG(app, "diamond", "1",
    dag.Limits{MaxNodes: 100, MaxParallel: 4}, child)
// Check err; start app before submitting.
result, err := h.Run(ctx, "graph-001", []dag.Node[int]{
    {ID: "a", Input: 1},
    {ID: "b", Input: 2, DependsOn: []string{"a"}},
    {ID: "c", Input: 3, DependsOn: []string{"a"}},
    {ID: "d", Input: 4, DependsOn: []string{"b", "c"}},
})
// Check err and node statuses; result.Values["d"] == 11 on success.
```

节点的入口步骤按声明顺序读取已提交的父节点结果。如果第一个业务步骤用 `workflow.Compute` 声明，入口读取和计算可以共用一次尝试。重试时会重新读取父结果。`workflow.Do`、`workflow.Transform` 和将计划的内联步数设为 1 都会保留入口检查点。

在 PostgreSQL 上，`Submit` 和 `Run` 提交的封闭图可使用图级租约。节点计划需由一个允许安全重放的同步步骤组成，并启用内联执行。`workflow.Compute` 默认声明这种步骤。开放图、带独立持久步骤的计划以及配置了节点中间件、尝试观测、跟踪或自定义通知器的新图使用逐节点租约。两种路径复用同一个 Worker。

拥有图租约的 Worker 在内存维护就绪节点和依赖计数，在一笔事务提交批量结果、依赖更新和重试进度。租约围栏和检查点序号保护提交。同一批中，子节点可以使用已经计算的父结果。接管者读取已提交结果，重跑未完成的计算。`Snapshot` 中尚未提交的本地工作仍显示为 `pending`，尝试次数以持久化的重试进度为准。

## 生命周期

| 接口 | 语义 |
|---|---|
| BindDAG | 注册统一类型的节点计划 |
| Submit / Run | 提交封闭图；Run 随后等待 |
| Create | 创建开放图 |
| Append | 按拓扑顺序追加节点 |
| Seal | 封闭拓扑 |
| Snapshot | 读取图状态 |
| Await | 观察持久化结果，不参与调度 |
| Cancel | 原子封闭并撤销执行租约 |
| Submit + gormqueue.Write | SQL 领域记录与封闭图原子提交 |

开放图空闲后仍可追加。节点 ID 只允许小写 ASCII 字母、数字、下划线和连字符；依赖必须先声明。响应不确定时先 Snapshot 对账。重启使用相同绑定名、版本、逻辑 ID；不兼容的计划语义或编码需提升版本。父节点结果按声明顺序加载。Done 表示封闭且全部终态，不保证全部成功。

SQL 和 Redis 确认封闭图的终态提交后唤醒同一适配器实例里的等待者，也可以通过轮询运行计数器发现外部提交。节点元数据和结果从存储读取。等待超时后可以用同一个逻辑图 ID 重新连接。

## 存储与边界

SQL 三表与 Redis 原生 Hash、邻接及 ZSet 支持同一逻辑契约。围栏终态、依赖释放、并发额度补充、下游入队同一事务提交。SQL 批量插入图节点与边，批量更新成功依赖和准入状态。同一运行图中可合并的 SQL 完成操作共用图锁，每个事务统一补充额度。SQL Worker 提交本路由的 `Next` 检查点时可保留租约。SQL 通过一次查询按声明顺序读取父节点引用和持久结果。SQL 和 Redis 分批获取图的最终结果。

失败阻断待执行后代，独立节点继续。取消不撤销外部副作用；任务尝试可能重复。最大 1000 节点，Redis 单批输入 16 MiB。SQL Outbox 不支持，图级清理接口尚未提供。图节点不能走普通重放、独立取消或嵌套 Join。没有新增图级持久截止时间；节点沿用 Worker 策略。Submit + gormqueue.Write 仅支持 SQL。

## 业务示例

- [自动化测试](../../examples/automated-testing/README.zh-CN.md)：测试矩阵、条件重试占位与发布门禁。
- [深度研究](../../examples/deep-research/README.zh-CN.md)：共享上下文、证据汇合。
- [科学发现](../../examples/scientific-discovery/README.zh-CN.md)：Search 收敛后显式提交 DAG 核验，不增加实验预算。

四后端共享集成契约，DAG 核心验证见 [CI 47646436953](https://github.com/liangyt123/stepharbor/actions/runs/47646436953)。
