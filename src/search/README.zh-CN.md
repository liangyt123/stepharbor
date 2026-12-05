# 持久多轮搜索

[English](README.md)

Search 把调用方的类型化 Generate / Update / Stop 策略与既有子工作流组合，复用普通 Worker 和持久 Spawn/WaitAll/Join，不新增调度器、存储或排序实现。

- 每轮原子保存候选引用并派生子任务。
- 汇聚返回按生成顺序排列的类型化评价，包括失败和取消回执。
- 领域状态经持久 Next 提交后再派生下一轮，generation 区分 Group。
- MaxRounds、MaxPerRound、MaxCandidates 限制搜索。MaxCandidates 统计已派发评价，不代表 token、费用或远端执行次数；累计预算由应用接入 budget.Store。
- Stop 判断业务终止条件；无候选、预算上限与超时分别返回状态。
- 超时保留未完成 Group，不自动取消远端工作或释放预留；须显式对账。父任务和子任务终态后显式回收历史。
- 策略可能重放，保持外部幂等与稳定执行 ID。领域历史、大型证据放入 Artifact，而不是无限扩大检查点。
- 父子使用不同 kind；子 Worker 使用感知汇聚的 ChildStore，与父任务同一事务域。支持 SQL 事务派生与单实例 Redis 结构化派生。

本包不实现科学模型、束搜索策略、打分函数、重试调度器或预算/产物生命周期。参见[科研示例](../../examples/scientific-discovery/README.zh-CN.md)。

类型化派生复用 `orchestration.SpawnWait`，与递归工作流共用原子派生适配，不引入新调度器。
