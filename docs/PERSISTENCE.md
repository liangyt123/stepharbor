# Persistence internals

[简体中文](PERSISTENCE.zh-CN.md)

[Architecture](../ARCHITECTURE.md) · [User guide](../GUIDE.md)

This reference describes the shared queue and worker design, including its evolution. Earlier descriptions of isolated effects refer to ordinary, non-opt-in effects; explicitly grouped and join-aware completion share the fenced transaction core. The latest controller refinements supersede earlier cooldown defaults.

## SQL fast paths and batch semantics

SQL Claim locks eligible rows and updates up to 100 fenced rows per SQL
statement inside the same transaction. SQL Next/Complete without outbox uses
a conditional UPDATE as the row lock and fence check, avoiding a redundant
SELECT; the result and any application effect remain atomic with the state.
Worker ApplyBatch coalesces independent, effect-free Next/Complete transitions
into bounded transactions (up to 32 items); results use bulk INSERT. Wait,
ordinary non-opt-in effects and outbox transitions retain isolated transactions. Stale fences and invalid items are reported independently. A SQL
statement or commit error may affect the whole shared transaction; every
unacknowledged item is returned as an error, not retried blindly.
Select Performance: worker.Latency to disable coalescing; the legacy ApplyBatch=1 override remains supported.

## Durable local continuation

On SQL stores without outbox, a worker may commit a Next checkpoint and
immediately execute it under the same live permit, eliminating the subsequent
Claim round trip. Each checkpoint remains durable; any Effect is still
committed atomically. A new fence invalidates stale workers, attempt resets
for the next step, and generation increases once. The default local execution
window is four steps; set MaxLocalSteps=1 to disable. Wait, Complete, retries,
foreign worker kinds and the end of a window use the ordinary queue path.
Outbox-enabled stores and adapters without ContinuationStore retain their
existing dispatch behavior. This is distinct from replay-safe Step Fusion:
local continuation keeps every checkpoint and does not replay completed effects.

## Shared lease manager

Each Worker.Run now uses one shared renewal ticker and a registry of active
leases instead of a goroutine and ticker per step. Short steps never issue a
renewal; due renewals use at most eight concurrent RPCs. Registration covers
handler and persistence. Errors cancel only the affected lease; entries are
lease-specific so an older renewal cannot cancel a local continuation. This
reduces goroutine/timer overhead. Slow renewal I/O and very large live
windows need further load validation.

## Batch lease renewal and local commit hints

The shared manager uses BatchRenewer when provided. All SQL backends use the
same bounded transaction of up to 64 individually fenced UPDATE statements;
no dialect-specific RETURNING is used. Stores without BatchRenewer retain
bounded concurrent individual renewals. Stale fences are isolated; a failed
transaction reports errors for all unacknowledged items.

For a single-process SQL application, configure `gormqueue.Store{DB: db,
Wakeup: &queue.Wakeup{}}` and share that Store (or the same Wakeup pointer)
with producers and workers. Successful Transact commits broadcast a local
ready hint. Isolated SQL completions without effects notify their result
waiter directly. SQL and Redis Apply batches use `Wakeup.NotifyApplied` after
acknowledged commits. Failed items leave their waiters subscribed, and a
successful batch broadcasts one ready hint. Workers subscribe before Claim and wake on the hint
when idle, with adaptive polling retained for deadlines, external writers,
missed hints and future-ready jobs. If an explicit distributed Notifier is
configured it takes precedence. Local hints are not a durable message bus;
external transactions not using Store.Transact must notify after commit or
rely on polling. Wakeup is opt-in; no global registry or goroutine is added.

## SQL portability contract

SQLite, PostgreSQL and MySQL share the queue contract and portable transaction
paths. PostgreSQL combines `SKIP LOCKED` selection, lease assignment and
checkpoint return in one statement. It also writes a plain completion and
its result in one fenced statement. Both use built-in CTE and `RETURNING`
support. SQLite and MySQL use the portable paths. The SQL paths share the
same ordering, stale-fence, result atomicity and post-commit wakeup contracts.

## Portable batch submission

Use Plan.EnqueueBatch with []workflow.Submission[S] in Store.Transact. Return
any error from the transaction callback. SQL emits up to 32 jobs per INSERT
and batches outbox rows in the same transaction. Other stores fall back to
Enqueue; Redis already stages multiple writes in Transact. Duplicate IDs
or later chunk failures roll back the SQL transaction. No dialect branch or
specific SQL extension is required. The Activity Task scenario uses this API.

## Await workflow results

Plan.AwaitResult(ctx, store, jobID, 0) uses a targeted in-process completion
hint when the store has a shared queue.Wakeup and falls back to 500ms polling.
It subscribes before reading the durable result, releases the subscription
on every exit, retries only ErrResultPending, and never trusts hints as
results. SQL and Redis implement the same API. Failed/missing jobs with no
result wait until context cancellation; always provide a bounded context.
Other adapters must wrap their not-ready result error in queue.ErrResultPending
for polling; genuine DB and decoding failures are returned immediately.
Agent Harness and Voice Room scenario tests exercise this path.

## Unchanged checkpoints

Continue, GoTo and Wait with workflow.WithUnchanged() explicitly declare that
state is identical to the current step input (including nested references).
Only use these helpers for truly read-only state transitions. The runtime
reuses encoded bytes only if every step in a fused execution window preserves
state. SQL and Redis omit checkpoint writes for such Next/Wait transitions;
legacy adapters can still use Transition.Payload. A pending callback re-wait
also preserves the original checkpoint. Fence, generation and lease updates
remain durable. This does not implement arbitrary state deltas or alter the
schema. BenchmarkUnchangedCheckpoint compares a 64 KiB pseudo-random state.

## Typed state within durable continuation

Spec.ReuseLocalState is opt-in. A private handler per claimed execution
window retains a single decoded successor state, consumed only after the
worker acknowledges Advance and the next job's ID, kind, version, generation,
replay, attempt and encoded bytes match. The durable checkpoint is still
serialized and committed before the next step. Effects and asynchronous
boundaries discard the candidate; retries and new claims decode storage.
Only opt in if state round-trips without semantic loss under the configured
codec, including custom serialization, ignored fields, pointer aliasing and
map/slice semantics. Handlers must not retain mutable references or modify
returned state asynchronously. Default behavior remains decode-on-step.
The activity example opts in with a value-only state and unchanged check.

## Portable multi-row Apply

Independent Next/Complete transitions without effects or outbox share one
transaction. Consecutive primary-key-ordered rows of the same update shape
use one multi-row conditional UPDATE, with ordinary CASE expressions for
per-job next kind and changed payload. KeepPayload groups omit payload writes.
Large payload groups are bounded to a 1 MiB budget (individual larger payloads
use the existing single-row path). Every UPDATE includes state, lease expiry,
and individual fence checks. A mismatch in affected row count aborts the
speculative transaction and falls back to individually fenced updates;
no successful result is published before commit. Infrastructure/commit
errors are returned without speculative replay. Wait, non-opt-in effect and outbox transitions retain isolated Apply;
explicit grouped effects and join-aware completion share the fenced core. The implementation is shared by all
SQL backends; no RETURNING or dialect-specific branching is required.

## Metadata-only control operations

Callback delivery locks only job identity, state, wait and dispatch fields;
callback/result reads project only their payload. Replay without outbox is a
single conditional UPDATE; with outbox it locks only replay/dispatch metadata.
Claim still loads the durable checkpoint needed for execution in the same
query. Outbox Claim updates bounded groups of up to 100 fenced rows instead
of one statement per row. All use the same portable SQL adapter. No physical
schema migration or extra query on the ordinary Claim path is required.
BenchmarkLargeCheckpointProjection compares whole-row and metadata-only reads
for a 1 MiB SQLite checkpoint, not production workflow throughput. Physical
checkpoint separation remains a separate design decision: measure the benefit
against extra reads, transactional writes and migration costs first.

## Bounded persistence I/O and adaptive batching

When Resources is configured, worker Claim and actual Apply/Advance/Retry/Fail
or ApplyBatch calls use the shared DatabaseSlots limit. A batch submitter
parks CPU but does not acquire the database lane while waiting for collection;
only the dispatcher acquires one permit for the actual batch. Explicit business
Scope.Database calls share the same lane. Renewal and outbox maintenance keep
their existing independent scheduling to avoid delaying lease safety behind
ordinary work; this is not a global database connection limit. Effects must
use the provided transaction rather than recursively acquiring the lane.
Set DatabaseSlots explicitly for workloads previously relying on unbounded
worker persistence concurrency (default is one). AdaptiveApply is opt-in:
isolated submissions after idle flush immediately, queued items are drained
first, and the delay shrinks for singleton batches and grows for filled batches
between min(25us, ApplyDelay) and ApplyDelay. Hard concurrency, batch size,
and timeout limits do not change. This is not dynamic live-slot resizing.

## Persistence v2

BatchAdvancer shares the bounded worker persistence dispatcher; the SQL
adapter commits independent Next transitions using fenced multi-row UPDATEs
and returns successor leases only after acknowledged commit. DisableBatchAdvance
restores individual continuation writes. Mixed Apply/Advance groups retain
queue order. workflow.BatchEffectOption on GoTo or Complete explicitly opts independent database-only effects
into shared transactions. Effect failure may roll back unrelated eligible
jobs in that chunk; use ordinary Effect when independent rollback or ordering
is required. Stale-fence fallback occurs before effects. Advance fallback
commits each valid lease independently. The activity award example uses the later GroupedEffect form because its unique-key insert is independent and idempotent.

Fixed parameterized SQL on single-row Apply/Advance/Renew bypasses GORM's
model update builder while retaining dialect quoting, placeholders and native
transaction handles. No backend-specific SQL branch is added. The optional
ReadyProbe uses a metadata-only non-locking SELECT after empty Claim; it skips
empty transactions but positive hints still require ordinary fenced Claim.
Local wakeups bypass probing; polling remains bounded. Redis RenewBatch uses
64-command EVALSHA pipelines with definite NOSCRIPT fallback only. Actual
performance must be verified by CI and repeated profiles.

## Persistence grouping and direct SQL execution

The dispatcher stably groups independent Apply and Advance submissions in a
bounded collection instead of splitting interleaved operations into singleton
runs. Duplicate job IDs, Wait, and non-opt-in effects prevent reordering.
ObservePersistence reports actual adapter dispatch size/capacity, operation
and duration (not the count of database statements inside that dispatch).
The callback must be non-blocking and safe across worker instances.

Construct a typed group once with queue.NewEffectGroup(func(tx, []T) error),
then use workflow.GroupedEffectOption on GoTo or Complete. The SQL
adapter invokes matching adjacent effect groups once, after all valid job
fences and result writes. Stale items are excluded. Effects execute within the
same transaction; failure rolls back the chunk. A singleton or a store without
grouping executes the same function with one item. Groups must be independent,
immutable database-only writes. The activity award example issues one
multi-row idempotent INSERT per group rather than one INSERT per job.

Private fixed Apply/Advance/Renew updates, multi-row fenced updates and direct
result inserts now use the active GORM connection/transaction's ExecContext
with GORM's dialect binder and quoting. The logger and ParamsFilter remain
active; model/Raw callbacks are deliberately bypassed for these private queue
statements. No backend-specific SQL logic or schema change. Other operations
and user effects retain their existing GORM paths. A cumulative Transaction
profile includes driver/database I/O and descendants, so a high percentage
alone is not evidence that ORM reflection is the bottleneck.

### Optional persistence scheduling policies

PersistenceShards=2 permits two concurrent batch dispatchers, using stable
job-ID routing; the existing database lane remains the hard concurrency bound
when Resources is supplied. Sharding can fragment batches and is opt-in.
AdaptiveAdvance bypasses the batch queue for an effect-free continuation when
no other successful handler is persisting, without bypassing the database lane.
DisableBatchAdvance and DisableBatchEffects permit direct, isolated commits.
All policies are opt-in; unchanged defaults preserve previous behavior.
ObservePersistence now reports direct commits separately and mean per-item
queue residence for batch dispatches, including database-permit wait. The
callback must be concurrency-safe and non-blocking.

### Measured direct-first defaults

Same-runner A/B showed direct commits leading three PostgreSQL/MySQL business
scenarios; the agent loop and Redis load retain advantages from batching.
Worker Performance now defaults to Auto: a continuation-capable store
uses direct commits; eligible non-continuation stores also start direct in Auto.
Explicit legacy tuning retains its configured behavior. Latency and Throughput select
the paths explicitly. The agent example opts into Throughput;
other SQL examples use direct-first Auto. This is a capability/workload policy,
not a database dialect branch. Do not automatically switch shared-effect
rollback semantics at runtime. Shards and adaptive Advance remain opt-in.
Native fixed SQL remains unchanged because A/B results were mixed; the full
manual A/B retains a GORM Exec diagnostic variant.

### Adaptive persistence controller (Auto)

Auto without explicit advanced tuning uses two bounded, per-worker-run
controllers for effect-free Apply and Advance. All eligible Auto workers start direct, including Redis. Legacy/fixed modes keep their configured starting path. Explicit Latency, Throughput,
legacy tuning, single-concurrency and outbox workers do not explore. Wait,
Effect (including opt-in grouped effects), Retry, Fail and Renew are not
experimented on. Auto uses isolated Apply/Advance for Wait and Effect.
Throughput still permits explicitly authorized shared-effect batching.

Each controller observes successful acknowledged completions, elapsed
persistence time including queue/resource wait, bounded histogram tail
estimates, and concurrent submission pressure (overlap observed at admission or completion). It requires windows of at
least 128 completions and one second, with at least half seeing competing
persistence calls, and three qualifying windows before probing. The baseline
uses EWMA 0.2. Three qualifying probe windows with >~15% completion-rate
gain and bounded p95/p99 are needed to accept batching; direct can also win
with comparable throughput and substantially lower p95. Failed probes,
sparse load and batch write errors stop the experiment; five-second cooldown
prevents oscillation. Probes expire after ten seconds even without enough
completions; the next admission or completion returns to the prior policy.
Only future submissions change route, never replay an
ambiguous write. Old in-flight samples are discarded by policy epoch.
Batch collection also uses bounded adaptive delay. This first implementation
uses observed completion rate as a proxy under concurrent demand, not a
proof of comparable external offered load or globally optimal throughput.
Tail estimates are bucketed, not exact. No automatic dispatcher scaling,
SQL dialect branches, new configuration options or long automatic A/B job.

Renew and RenewBatch handle zero changed rows due to timestamp precision
by checking the same live fence on that connection/transaction, rather than
misreporting a valid unchanged renewal as lease loss.


### Auto batch capacity and delay

Auto owns a dispatcher-local collection policy in addition to the two route
controllers. It starts at min(4, maximum), stays between min(2, maximum) and
min(16, Concurrency), and evaluates eight actual collections per window.
Sustained homogeneous full batches grow by one; sparse collections, observed
errors or disproportionate service/acknowledgement cost shrink capacity by
half. Two windows of cooldown follow a decrease. Collection delay starts at
up to 100us, shortens for full/idle/sparse or regressing batches, and may
increase in moderate-fill windows only if cost and latency are not worsening
(maximum remains ApplyDelay). The reported Capacity is now the actual
collection limit for that dispatch. Mixed Apply/Advance groups cannot count
as a full homogeneous batch. The route controller continues to judge the
resulting end-to-end completion rate and estimated tail latency.

No new public settings; explicit profiles/legacy tuning retain their existing
fixed limits and delay behavior. This is a bounded heuristic, not a proven
optimal capacity search. Both operation types share one dispatcher capacity
policy; adapter chunk limits, Claim/Renew batching and DB concurrency are
unchanged. No already-admitted writes are replayed on a capacity change.

### Sustained-load controller refinement

All eligible Auto workers start direct. Sixteen consecutive non-overlapping
completions or a long idle gap restore direct without waiting for 128 samples.
Rejected probes back off 15/30/60 seconds; a genuine sparse regime clears
stale evidence. A Batch route probe uses the configured bounded full capacity
and coalescing delay for a stable comparison, rather than testing a moving
2–4-item candidate. Once accepted, dispatcher capacity tuning resumes from
the tested limit. Fixed profiles are unchanged. No dialect-specific policy,
new public knob, or repeat execution is introduced. This improves the search
procedure, not a guarantee of 95% throughput; long-run tests must verify it.

## DAG persistence

SQL uses `<prefix>_dag_runs`, `<prefix>_dag_nodes`, `<prefix>_dag_edges`; a composite ready index replaces a separate ready table. Redis uses native hashes, ordered adjacency and per-run sorted sets inside the existing staged-write queue Lua script. Fenced completion, dependency release, permits and downstream enqueue share one transaction. Canonical outputs remain in ordinary result storage. Graph worker routes must not be claimed by ordinary workers. SQL outbox and explicit graph retention/release are not implemented; Redis graph results are excluded from ordinary purge. No DAG-specific throughput measurement is claimed. See [DAG contract](../src/dag/README.md).

Eligible sealed PostgreSQL runs use one queue job for execution ownership.
A checkpoint checks the lease and graph revision, commits all changed node
rows and writes canonical results in the same SQL statement. Queue lease
renewal, retry and cancellation use the existing Worker and adapter. Open
graphs and plans with independent node checkpoints use ordinary DAG jobs.
