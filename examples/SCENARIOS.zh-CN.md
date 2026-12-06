# 场景验证

[English](SCENARIOS.md)

[示例](README.zh-CN.md) · [性能](PERFORMANCE.zh-CN.md)

Redis 合成吞吐量基准不能替代业务正确性验证。以下测试执行实际示例流程与业务 SQL；CI 提供专用临时服务。

| 场景 | 常规规模 | 负载规模 | 正确性检查 |
|---|---:|---:|---|
| 帖子匹配 | 12 帖 | 120 帖 | HTTP 提交、重复幂等键、审核回调、拒绝、SQL 召回、复合记忆键、最终状态与互动数 |
| 语音房 | 12 会话 | 120 会话 | 并发重复加入、离开、积分不重复发放、释放座位与参与者 |
| 活动任务 | 30 任务 | 600 任务 | 重复奖励请求、未达标、唯一奖励和结果 |

从模块根目录运行：

```sh
go test -v -count=1 ./examples/...
STEPHARBOR_SCENARIO_LOAD=1 go test -v -count=1 -run 'Test(VoiceRoom|Activity|Postmatch)SQLScenario' ./examples/...
```

| 环境变量 | 用途 |
|---|---|
| STEPHARBOR_POSTGRES_TEST_DSN | PostgreSQL 专用测试库 |
| STEPHARBOR_MYSQL_TEST_DSN | MySQL 专用测试库，含 parseTime=true |
| STEPHARBOR_REDIS_TEST_ADDR | 独立 Redis 测试地址 |
| STEPHARBOR_SCENARIO_LOAD | 设为 1 扩大负载规模 |

**禁止使用生产数据库。** 测试前后可能删除示例表；SQLite 使用临时文件。负载为有界并发突发，非定速 QPS；SCENARIO_REPORT 给出实测吞吐。模拟模型不包含真实 LLM 延迟和外部限流。

## 分场景性能分析

运行 `bash scripts/profile-scenarios.sh`，使用同样的专用数据库。13 个场景/后端组合分别运行独立测试进程，输出 CPU、heap、mutex、block profile、flat/cumulative top、heap in-use 与场景/SQL 指标。未插桩负载作为基线。

SQL logger 的时间为客户端观测值，连接池等待另计；统计含初始化和结果校验。PostgreSQL 计数为数据库级，MySQL 为服务器级；PostgreSQL 等待采样不是精确锁时长。SQLite 只有连接池等待而无服务端锁计数。Agent 审批超时和测试轮询属于场景开销。插桩吞吐不可直接与未插桩基线比较。

## CI 层次

每次 PR 与 main push 并行执行 vet、单元/集成、race、分后端场景及基准。场景先运行未插桩负载，再做常规规模 race；四后端使用隔离 Runner/服务。四个指定业务场景由矩阵覆盖，不计入核心 coverage。Redis 100/5000 jobs/s 端点常规执行；完整阶梯和 13 组业务 profile 由手动 Performance workflow 提供。待工作流存在于默认分支后，可在 Actions 选择目标分支运行。STEPHARBOR_PROFILE_BACKEND 可限制单后端。PR 新提交取消旧 CI；并行缩短墙钟时间，不减少 Runner 总分钟数。

## 持久化配对 A/B

Persistence A-B 的四后端作业并行；每个后端在同 Runner 与服务上顺序比较基线 6f8e6a6 和当前提交，GOMAXPROCS=2、预编译、全新数据，两轮反序、无插桩。SQL 变体隔离 direct Advance、禁用共享 Effect、全直提、双 dispatcher、混合策略与旧 GORM Exec（仅临时 worktree 补丁）。Redis 对比基线、当前、直提、分片、混合及定速 5000/s。产物包含原始样本、配对变化中位数、批填充及排队时间。两轮仅诊断，不改变生产默认。

手动 quick 默认比较基线与当前两轮；full 包含全部诊断变体（含强制合批）。Agent 超时覆盖使用独立 250ms 计划，不改变生产超时。应用只需选择 worker.Config.Performance（Auto、Latency、Throughput）。STEPHARBOR_PERSISTENCE_VARIANT=auto 可覆盖测试的固定吞吐偏好。短场景未必达到 Auto 128 完成/一秒观察窗口；确定性单测验证路由、冷却、尾延迟拒绝、epoch、失败与超时。容量/延迟调节单测覆盖增长、收缩、混合组、错误与硬边界，dispatcher 集成测试检查不丢失或重复提交。

## 持续 Auto 验证（显式启用）

Persistence Sustained 执行真实 Agent Harness 流程，模拟立即审批并保留工具回执。6 秒低负载（1 客户端）、24 秒高负载（24 客户端）、6 秒恢复（1 客户端），Worker 持续运行。Auto、Direct、Throughput 使用相同并发 8、数据和客户端数，在各隔离 Runner 上反序两轮，每阶段排空并核对结果，每完成任务两条工具回执。报告完成率、端到端 P50/P95/P99、逐秒实际路由及容量范围。闭环吞吐不是外部定速 QPS；不设置易波动性能门槛。普通 CI 跳过；默认分支已有 workflow 时手动运行，或给 PR 加 performance-test 标签。

首次持续实验发现 Redis 冷启动、重复失败探测与探测批未填满。后续 Auto 直提启动、失败退避，并先测稳定满容量候选；Redis 清理仅对专用命名空间做有界 UNLINK，超时 30 秒。收益应重新配对测量。

## 通用计算场景

| 示例 | 验证内容 | 后端 |
|---|---|---|
| 科学发现 | 四轮实验搜索、累计预算、幂等执行与产物校验 | SQLite、PostgreSQL、MySQL、Redis |
| 新闻舆论 | 三轮证据、时点隔离与去重 | 四后端 |
| 自动优化 | 五组真实工作流负载、两轮搜索 | SQLite |
| 深度研究 | 嵌套派生汇聚、单递归 Worker | 四后端 |
| 流式处理 | 准入窗口、批处理、聚合与背压 | SQLite |
| 多智能体 | 并行审核、修订与共识 | 四后端 |
| 模型训练 | 持久异步等待、重复回调、模拟资源与产物 | SQLite |
| 自动化测试 | 阶段矩阵、选择性复测、远端证据与拒绝式发布门禁 | 四后端 |

这些是可执行验证示例，不是生产集成。模型、新闻和训练为模拟数据；优化器的本地测量不是统计意义的性能研究。不宣称递归取消、真实 GPU、股票预测或无限持续生产流。

## 已验证快照

[CI 47532775133](https://github.com/liangyt123/stepharbor/actions/runs/47532775133)，提交 5042933：八项 CI 全通过，含六个新增示例及四后端科研搜索。

[CI 47534958843](https://github.com/liangyt123/stepharbor/actions/runs/47534958843)，提交 e1f4b80：八项 CI 全通过。自动化测试平台在四后端均执行全绿矩阵七次、阻断矩阵四次，每个后端十一条唯一远端执行记录。基础版自动化测试四后端亦通过。

## DAG 集成验证

配置已有专用测试数据库环境变量后执行 `go test -v ./... -run 'Test(IndependentDAG|DAGBindingAllBackends|DAGSubmitSQLAtomic)'`。缺少服务地址的子测试会跳过。四后端共享无波次依赖释放、追加封闭、并发额度、失败、取消围栏和重新打开等契约测试。SQL 准入测试覆盖回滚，Redis 拒绝 SQL 回调。三个迁移后的 HTTP 示例保留原 Search/Tree 回归测试。DAG 核心四后端验证：[CI 47646436953](https://github.com/liangyt123/stepharbor/actions/runs/47646436953)，不代表新吞吐基准。
