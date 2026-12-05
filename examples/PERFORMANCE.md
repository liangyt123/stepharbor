# Performance baseline and first SQL optimizations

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
Compare full scenario performance and SQL counts in the next CI; the new
implementation has not yet been measured.
