# 性能说明

[English](PERFORMANCE.md)

[场景验证](SCENARIOS.zh-CN.md) · [持久化设计](../docs/PERSISTENCE.zh-CN.md) · [可复现性能基准](../benchmarks/README.zh-CN.md)

## 当前可复现基准

当前版本的可重复测量请使用独立的[性能基准套件](../benchmarks/README.zh-CN.md)。下方历史观察不代表当前 main 的性能保证，不能作为当前版本的实测数据引用。

## 历史基线

早期 CI 47511668572、profile job 145648118939 的 pprof 与 SQL 报告。以下为历史观察，不代表当前实现的性能保证。

| 场景/后端 | 观察 |
|---|---|
| 活动任务/PostgreSQL | GORM Transaction 累计 CPU 69.27%；Store.Apply 54.19%；600 任务 900 次加锁读取 |
| 帖子匹配/PostgreSQL | 760 次 Apply 加锁读取；120 次重复提交错误/回滚；GORM Transaction 累计分配 62.45% |
| 语音房/PostgreSQL | 480 次任务锁查询，均值 26.58ms；WALWrite 与行/事务等待 |
| 语音房/MySQL | 689 次 InnoDB 锁等待，全服务器累计 10020ms |
| Agent/PostgreSQL | 7200 次 Claim 读取、7066 次结果查询、6942 次未命中 |
| Agent/SQLite | Claim 累计分配 63%；连接池等待 22806ms |

短插桩测试不是生产延迟。审批超时/重启等待、连接池及服务器累计量不能直接归因于框架。首轮优化去除冗余 Next/Complete 读及逐行 Claim 更新、合批纯推进、避免已知重复 Postmatch INSERT 错误并增加测试空闲连接。Agent 轮询调整为最大 100ms 空闲领取、20ms 结果轮询，应与引擎本身收益分离。语音房锁顺序保留。后续引入持久局部续接、便携 Fence 批更新和续租、原生 SQL 执行、显式分组 Effect、自适应提交及共享子任务终态核心；不使用 PostgreSQL 专属 CTE/RETURNING。

## 实测场景快照

[CI 47532775133](https://github.com/liangyt123/stepharbor/actions/runs/47532775133)，提交 5042933，8/8 成功。四后端科研四轮十实验、新闻三轮九评价、递归研究四叶子、协作两轮四审核通过。SQLite 优化器实测五组配置，单次胜出为 8 Worker / Throughput，576.63 jobs/s。ETL 处理 544 条（466 条有效），训练为四模拟任务。

[CI 47534958843](https://github.com/liangyt123/stepharbor/actions/runs/47534958843)，提交 e1f4b80，8/8 成功。自动化测试平台四后端均执行绿矩阵七次、阻断矩阵四次，每后端十一条唯一远端记录；基础版也通过。

以上为合成正确性验证和单次优化测量，不是后端性能排名或生产 SLA。使用同 Runner 成对重复实验、相同负载及插桩设置比较性能。
