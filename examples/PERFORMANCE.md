# Performance

[简体中文](PERFORMANCE.zh-CN.md)

[Validation](SCENARIOS.md) · [Reproducible benchmark suite](../benchmarks/README.md)

## Current reproducible benchmarks

Use the dedicated [benchmark suite](../benchmarks/README.md) for current, repeatable measurements. The historical observations below are not current performance guarantees and must not be presented as measurements of the current main revision.

## Historical baseline

The following records an early optimization stage, not the current performance guarantee.

Baseline: CI run 47511668572, profile job 145648118939. The raw pprof/SQL
reports are the source of the following observations.

| Scenario/backend | Observation |
|---|---|
| Activity/PostgreSQL | GORM Transaction 69.27% cumulative CPU; Store.Apply 54.19%; 900 locked reads for 600 jobs |
| Postmatch/PostgreSQL | 760 Apply locked reads; 120 duplicate submission errors/rollbacks; GORM Transaction 62.45% cumulative allocation |
| Voice room/PostgreSQL | 480 job lock queries, mean 26.58ms; WALWrite and row/transaction waits |
| Voice room/MySQL | 689 InnoDB lock waits, 10020ms cumulative server-wide wait |
| Agent/PostgreSQL | 7200 Claim reads and 7066 result queries, 6942 result misses |
| Agent/SQLite | Claim path 63% cumulative allocation; pool wait 22806ms |

These are instrumented short tests, not production latency. Agent profiles
include intentional approval timeout/restart waiting; server counters and
pool wait time are aggregate. The first optimization removes redundant
Next/Complete row reads and per-row Claim updates, batches pure transitions,
avoids known duplicate Postmatch INSERT failures and retains more idle
connections in SQL test fixtures. Agent test polling is changed to a 100ms
maximum idle claim interval and 20ms result polling; compare query counts
and latency as well as throughput. This change to the workload/connection
configuration must be separated from engine-only gains. Real business
effects and wait callbacks are not coalesced. Voice room lock ordering is
preserved; further optimization needs focused contention measurements.

Second framework iteration: bounded local durable continuation skips a second
Claim after Next (including transactional effects), without skipping the
checkpoint. Claim uses the same portable fenced batch update on all three SQL
backends. The experimental PostgreSQL-only CTE/RETURNING paths have been removed.
Lease renewal also shares a bounded transaction of fenced updates, with no
database-specific implementation.
Later revisions add native fenced execution, grouped effects, adaptive persistence and shared child completion. Use same-runner paired experiments to quantify differences.


## Verified scenario snapshots

[CI 47532775133](https://github.com/liangyt123/stepharbor/actions/runs/47532775133), commit 5042933, 8/8 jobs successful. Four backends completed the scientific (4 rounds/10 experiments), market (3 rounds/9 evaluations), deep research (4 leaves) and multi-agent (2 rounds/4 reviews) cases. The SQLite optimizer measured five trials; one observed winner was 8 workers / Throughput, 576.63 jobs/s. ETL processed 544 records (466 valid); training used 4 simulated jobs. These are synthetic correctness fixtures and a single observed optimization run, not comparative backend benchmarks or production SLA.

[CI run 47534958843](https://github.com/liangyt123/stepharbor/actions/runs/47534958843) (commit `e1f4b80`): all eight jobs passed. On SQLite, PostgreSQL, MySQL and Redis, the testing platform executed seven green-matrix attempts and four blocked-matrix attempts, with eleven unique remote execution records per backend. The basic automated-testing scenario also passed on all four backends.

See [persistence internals](../docs/PERSISTENCE.md) for current implementation details.
