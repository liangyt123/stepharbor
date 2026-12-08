# Durable cumulative budget

[简体中文](README.zh-CN.md)

Use this optional package when an agent must bound token counts, money
(in integer micro-units of a caller-selected currency), experiments or
compute milliseconds across concurrent workers. The scheduler controls
instantaneous capacity instead; the two concerns are independent.

```go
ledger.Create(ctx, "research_42", budget.Units{Tokens:100000, Experiments:100})
held := budget.Units{Tokens:2000, Experiments:1}
receipt, err := ledger.Reserve(ctx, "research_42", "experiment_7", held)
// Only run from an open reservation, under a workflow lease and with
// provider idempotency. A duplicate reserve is NOT an execution lease.
if err != nil || receipt.State != budget.Reserved {
    // stop or recover from the previously recorded receipt
}
// Run the bounded model request or experiment.
// After confirmed usage:
ledger.Settle(ctx, "research_42", "experiment_7", budget.Units{Tokens:1300, Experiments:1})
```

Always check returned errors in application code. Zero is a zero allowance,
not unlimited. Every dimension must fit; all four are reserved atomically.
Settlement releases unused units. Release is for work known not to have
consumed resources. Settled/released reservations are immutable; retries
with the same ID and identical values are idempotent. Different values
conflict. IDs are lowercase ASCII letters, digits, underscores or hyphens.
Each amount is bounded by 2^50 to preserve integer precision in Redis Lua.

SQL supports SQLite/PostgreSQL/MySQL through independent ledger and receipt
tables; call EnsureTables first. Redis uses a standalone server, atomic Lua
and a separate prefix, with durable persistence and noeviction required.
Neither adapter modifies ordinary queue keys or tables.

**Limits:** this is explicit accounting, not automatic provider metering,
not an execution lease, and not a distributed transaction with the workflow
or external service. Reserve before issuing work; configure provider hard
limits wherever possible. Overrun is rejected, but the actual external
expense cannot be undone. Never release an uncertain in-flight reservation:
reconcile it using provider receipts or conservatively settle the full hold.
No automatic expiry, hierarchical transfer, deletion or scope cancellation
integration yet. Ledger and receipt storage grows until an application
defines safe retention. Persist stable identities across process restarts.

Adapters: github.com/liangyt123/stepharbor/plugins/budget/sql and github.com/liangyt123/stepharbor/plugins/budget/redis.
