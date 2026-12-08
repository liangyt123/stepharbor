# 持久累计预算

[English](README.md)

可选 Budget 包用于约束多 Worker 的 token、资金（调用方指定币种的整数微单位）、实验次数与计算毫秒。Scheduler 负责瞬时容量，两者独立。

```go
ledger.Create(ctx, "research_42", budget.Units{Tokens:100000, Experiments:100})
held := budget.Units{Tokens:2000, Experiments:1}
receipt, err := ledger.Reserve(ctx, "research_42", "experiment_7", held)
// 仅在开放预留、有效工作流租约及供应商幂等条件下执行。
if err != nil || receipt.State != budget.Reserved {
    // 停止或从已有回执恢复。
}
// 执行有界模型请求或实验，确认用量后结算。
ledger.Settle(ctx, "research_42", "experiment_7", budget.Units{Tokens:1300, Experiments:1})
```

应用必须检查全部错误。零表示无额度而非无限。四维预算原子预留，每维均须满足；结算释放未用额度。Release 仅用于明确未消耗的工作。已结算/释放回执不可变；相同 ID 和值重试幂等，不同值冲突。ID 仅小写 ASCII 字母、数字、下划线和连字符。数值不超过 2^50，保证 Redis Lua 整数精度。

SQL 通过独立账本及回执表支持三后端，先 EnsureTables。Redis 独立实例用原子 Lua、独立前缀、持久化及 noeviction。不修改普通队列键或表。

**边界：** 显式记账，不是自动供应商计费、执行租约或跨服务事务。先预留再派发，尽可能设置供应商硬限制。超额结算会拒绝，但实际外部费用不可撤销。未知执行不可释放预留，须通过供应商回执对账或保守全额结算。尚无自动过期、层级转移、删除或 Scope 取消集成；应用负责保留策略与跨重启稳定身份。

Adapters: github.com/liangyt123/stepharbor/plugins/budget/sql and github.com/liangyt123/stepharbor/plugins/budget/redis.
