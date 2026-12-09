# Scientific discovery

[简体中文](README.zh-CN.md)

[Examples](../README.md) · [Architecture](../../ARCHITECTURE.md)

## Run the demo

From the repository root (Go 1.25+, CGO and a C compiler):

```sh
go run ./examples/scientific-discovery
```

Four rounds and ten budgeted synthetic experiments, with independent reproduction. Prints the best candidate (7), score (0) and evidence directory. Remove the retained directory after inspection. Start with `main.go`; the scenario tests exercise the same domain implementation.

## Overview

One-round parallel experiments and a four-round adaptive search integrate Rank, Budget, HTTP Executor and immutable Artifacts.

## Architecture

**[View generated architecture online](https://liangyt123.github.io/stepharbor/architecture-scientific-discovery.html)** · [All example architectures](https://liangyt123.github.io/stepharbor/architectures.html)

Regenerate locally from the repository root: `python3 scripts/generate-example-architecture.py --example scientific-discovery`. Open the generated local file `architecture/architecture.html` in a browser. The online preview reflects the latest successfully deployed main build; local generation reflects your current checkout.


**Reusable packages:** search, orchestration, rank, budget, executor, artifact.

## Run

From the repository root with Go 1.25+; SQLite examples require CGO and a C compiler.

```sh
go test -v ./examples/scientific-discovery
```

## Expected behavior

Multi-round fixture: ten experiments, optimum 7, score 0, stable replay without duplicate accounting.

## Boundaries

Deterministic local executor; repeat evaluation is not independent scientific proof; no GPU or real model.

## Detailed instructions

This example searches a deterministic objective in parallel and verifies the optimum. It uses the real durable parent/child queue, not an in-memory WaitGroup. The CLI runs the bounded search using `stepharbor.RunSearch`; `go test -v ./examples/scientific-discovery` exercises the separate integration scenarios. Set STEPHARBOR_SCENARIO_LOAD=1 for 1,000 child experiments; configure the dedicated SQL test DSNs described in [SCENARIOS.md](../SCENARIOS.md) for PostgreSQL and MySQL.

The parent atomically persists a Wait and spawns children. Separate child workers evaluate candidates, atomically record results, and wake the parent when all children terminate. The scenario recreates the adapter after spawn to exercise persisted state across restart. A real model/executor may replace the deterministic objective; this is not an autonomous scientific discovery system.

## Current limitations

SQL and standalone Redis, WaitAll, WaitAny, WaitFirstSuccess and WaitQuorum. Child workers must use the opt-in ChildStore and a dedicated workflow kind; ordinary workers must not claim those kinds. Parent and children share one SQL transaction domain. Terminal failures count toward completion; terminal child replay is disabled through ChildStore. Deadline does not cancel children. Direct-child Scope.Cancel is supported; recursive cancellation, automatic budget integration, GPU sandbox and distributed artifact storage are not yet implemented. Groups and receipts support explicit release after the parent completes and every direct child terminates; automatic discovery and retention scheduling are not provided. Redis parent spawn uses the structured Outcome.Spawn field; normal Redis workers still use existing Apply. Child workers must use orchestration.Redis.ChildStore(), which exposes a join-aware BatchApplier rather than forwarding ordinary terminal writes. Configure STEPHARBOR_REDIS_TEST_ADDR for the Redis scenario. New child results have one canonical copy: SQL queue result rows or Redis join receipts. Keep payloads bounded. SQL consumers must retain referenced result rows for the lifetime of their group. Redis ordinary result lookup expires when the child job is purged, while group history retains its payload. Prototype SQL receipts with inline payloads remain readable; existing duplicate bytes are not automatically migrated or deleted.

## Explicit cancellation

`orchestration.Scope{Group: group}.Cancel(ctx, store, "operator cancelled")` revokes ready/running direct children and persists terminal cancellation receipts in the same transaction. Previously completed children keep their results; repeated cancellation returns zero. WaitAll counts cancelled children and wakes the parent when the group terminates. Worker renewal/commit fences reject revoked leases, but a remote operation already in progress may continue until its own cancellation protocol stops it. Nested descendant scopes are not automatically cancelled, and deadline expiry does not automatically call Cancel. The cancellation operation is bounded to 1,000 direct children. Keep using dedicated child workers.

## Early decisions

Set group.Policy to orchestration.WaitAny (first terminal result), WaitFirstSuccess (first successful result) or WaitQuorum (group.Quorum successful results). The default remains WaitAll. A success-based policy also resolves with Satisfied=false as soon as the remaining children cannot achieve the threshold. The join event for non-default policies is "join-ready"; use store.Decision(ctx, group) to read its frozen terminal receipt snapshot in spawn order. Later receipts cannot change that snapshot. Results(ctx, group) continues to require all children to terminate. A parent may explicitly call Scope.Cancel to stop the remaining direct children after deciding. This is not automatic cancellation and does not release budget reservations. The new decision sequence fields are intended for newly spawned groups; old persisted groups from the unmerged prototype do not have a backfilled decision history.

## Remote executor and immutable artifacts

Run `go test -v -run TestScientificExecutorScenario ./examples/scientific-discovery`. This separate scenario uses a loopback HTTP execution service, SQLite execution ledger and local artifact storage. It submits 20 (200 in load mode) experiments with duplicate requests, recreates service/client, verifies artifacts and selects the correct optimum. The separate multi-round scenario below integrates the same executor contract with the durable parent/child workflow. See [executor contract](../../plugins/executor/README.md) for the adapter contract and limitations.

## SQL child completion batching

SQL child workers explicitly implement BatchApplier for consecutive plain completions of the same group (up to 32 items and a 1 MiB batch result budget). The adapter atomically commits fenced queue results and one aggregate group update. Stale leases are isolated by the known-rollback fallback; ambiguous infrastructure failures are not automatically replayed. Wait, spawn, effects, duplicate IDs and outbox stores retain isolated Apply. The decision snapshot resolves completions within the same committed batch in submission order. Redis child workers pipeline up to 64 individually atomic join-aware transitions, with a 1 MiB aggregate payload limit for multi-item batches; repeated IDs and nested spawns retain ordered isolated handling. Run `TestSQLChildCompletionBatch` with STEPHARBOR_SCENARIO_LOAD=1 to measure 1,000 children.

SQL batch completion now updates receipt metadata using one bounded CASE statement. The canonical result lookup reads at most 200 IDs per SQL query. Nonempty results missing from the canonical table fail explicitly instead of silently returning empty data.

Redis pipelining reduces network round trips; each script still independently updates its group. It does not combine group counters into one atomic batch. Transport errors can leave outcomes unknown and must be resolved by lease recovery. Run TestRedisChildCompletionBatch in load mode for 1,000 children.

## Group retention

Call `ReleaseGroup(ctx, group)` only after all consumers no longer need Results or Decision. A completed parent and a fully terminal direct-child group are required; failed parents remain replayable and cannot release. A repeated call returns false without error. SQL deletes group/receipt metadata and preserves canonical queue results; application-managed result retention must wait until release. Redis atomically moves successful payloads back to the ordinary result hash for still-present completed children, preserving their original result lifetime. A parent or child already purged by the supported Redis completed-job retention is not recreated. This relies on globally unique, never-reused IDs and no manual deletion of active job rows. Release does not recursively delete descendant groups, queue job rows, budget ledgers, or artifacts; each has its own lifetime. Stop external group readers before release; do not use manual table deletion to bypass the contract. Run TestReleaseTerminalGroup in load mode for 1,000 members.

SQL ordinary and child batches share the fenced update, result insertion, transaction rollback, stale-fence fallback and post-commit notification implementation. Single completion, failed completion and cancellation share the terminal receipt writer and decision state transition. Only the join-specific aggregate effect is injected; ordinary jobs do not touch group tables. Receipt membership mismatch is an explicit transaction error rather than silently acknowledging a newly fenced job with inconsistent history.

Child adapters explicitly allowlist shared queue capabilities (lease renewal, readiness and result notifications, result reads and event inbox), rather than embedding a concrete store. SQL also forwards validated Next-only continuation and batch continuation, readiness probes and outbox operations. Completion and failure remain join-aware. Redis forwards server-clock event expiry. The old raw embedded Store field is intentionally no longer exposed; construct adapters through ChildStore() and use dedicated child workflow kinds. Terminal replay remains prohibited.

## Multi-round search harness

Run `go test -v -run TestScientificMultiroundScenario ./examples/scientific-discovery`.
The generic src/search plan drives coarse hypotheses, adaptive refinement,
precision search and a distinct reproduction execution (four rounds, ten
experiments). The existing rank package selects the best evidence. Every
child reserves one experiment, submits a stable execution ID to the local
HTTP fixture, settles the confirmed terminal execution and verifies an
immutable artifact. Parent state retains evidence references, not traces.
The scenario re-creates plans and replays a settled child before committing
its result, checks exact usage and execution count, and rejects an extra
reservation. It runs on SQLite, PostgreSQL, MySQL and standalone Redis.
The reproduction uses the same deterministic objective and service, not an
independent scientific method or real model. The synchronous fixture does
not implement long-running external callback reconciliation; unknown
execution outcomes retain the reservation. Real research planning,
remote sandboxing and automated cleanup remain application responsibilities.
A distinct two-dimensional tuning scenario in src/search tests reuse.

## Shared search path

The single-round 10/100/1,000-candidate load and the adaptive external-executor example both use `search.Build`. The load uses one shared backend-parametric test implementation and reconstructs the plan after spawn. It is still a pure objective, not an HTTP executor benchmark. Search adds its own checkpoint and candidate bookkeeping; compare performance only against an equivalent revised workload.

`main.go` shows the investigation budget and RunSearch; `research.go` owns domain decisions; `demo_provider.go` assembles the simulated HTTP executor and artifact store, while `runner.go` implements the fixture service.

## HTTP service

Startup initializes storage and registers workflows without submitting jobs. Per-investigation budget of ten synthetic experiments, coarse/refine/fine/reproduction stages and immutable evidence. Budget creation is idempotent but separate from admission; a failed admission may leave an unused budget.

```sh
go run ./examples/scientific-discovery
curl -fsS http://127.0.0.1:8099/investigations -H 'Content-Type: application/json' -d '{"id":"first"}'
curl -fsS http://127.0.0.1:8099/investigations/first
go test ./examples/scientific-discovery
```

Set SCIENCE_DIR to change the persistent data directory. The previous command-line automatic scenario is now triggered through HTTP; underlying scenario tests remain.

### Search + DAG verification

After the bounded Search finishes, POST /investigations/{id}/verification creates a sealed verification DAG; GET on the same path reports its result. Ten parallel evidence checks (or the number of successful experiment artifacts) feed one multi-parent verification node. It revalidates immutable artifact digests, the fixture objective, observed ranking, and the previously executed reproduction. It does not run additional experiments or claim independent scientific proof. Search retains its partial-failure semantics and ten-experiment budget. Repeated POST is idempotent for the same immutable search result.
