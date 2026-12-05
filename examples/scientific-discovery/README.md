# Scientific discovery scenario

This example searches a deterministic objective in parallel and verifies the optimum. It uses the real durable parent/child queue, not an in-memory WaitGroup. The test is the runnable example: `go test -v ./examples/scientific-discovery`. Set STEPHARBOR_SCENARIO_LOAD=1 for 1,000 child experiments; configure the dedicated SQL test DSNs described in examples/SCENARIOS.md for PostgreSQL and MySQL.

The parent atomically persists a Wait and spawns children. Separate child workers evaluate candidates, atomically record results, and wake the parent when all children terminate. The scenario recreates the adapter after spawn to exercise persisted state across restart. A real model/executor may replace the deterministic objective; this is not an autonomous scientific discovery system.

## Current limitations

SQL and standalone Redis, WaitAll, WaitAny, WaitFirstSuccess and WaitQuorum. Child workers must use the opt-in ChildStore and a dedicated workflow kind; ordinary workers must not claim those kinds. Parent and children share one SQL transaction domain. Terminal failures count toward completion; terminal child replay is disabled through ChildStore. Deadline does not cancel children. Direct-child Scope.Cancel is supported; recursive cancellation, automatic budget integration, GPU sandbox and distributed artifact storage are not yet implemented. Groups and receipts have no automatic retention yet. Redis parent spawn uses the structured Outcome.Spawn field; normal Redis workers still use existing Apply. Child workers must use orchestration.Redis.ChildStore(), which deliberately does not expose the ordinary BatchApplier. Configure STEPHARBOR_REDIS_TEST_ADDR for the Redis scenario. New child results have one canonical copy: SQL queue result rows or Redis join receipts. Keep payloads bounded. SQL consumers must retain referenced result rows for the lifetime of their group. Redis ordinary result lookup expires when the child job is purged, while group history retains its payload. Prototype SQL receipts with inline payloads remain readable; existing duplicate bytes are not automatically migrated or deleted.

## Explicit cancellation

`orchestration.Scope{Group: group}.Cancel(ctx, store, "operator cancelled")` revokes ready/running direct children and persists terminal cancellation receipts in the same transaction. Previously completed children keep their results; repeated cancellation returns zero. WaitAll counts cancelled children and wakes the parent when the group terminates. Worker renewal/commit fences reject revoked leases, but a remote operation already in progress may continue until its own cancellation protocol stops it. Nested descendant scopes are not automatically cancelled, and deadline expiry does not automatically call Cancel. The cancellation operation is bounded to 1,000 direct children. Keep using dedicated child workers.

## Early decisions

Set group.Policy to orchestration.WaitAny (first terminal result), WaitFirstSuccess (first successful result) or WaitQuorum (group.Quorum successful results). The default remains WaitAll. A success-based policy also resolves with Satisfied=false as soon as the remaining children cannot achieve the threshold. The join event for non-default policies is "join-ready"; use store.Decision(ctx, group) to read its frozen terminal receipt snapshot in spawn order. Later receipts cannot change that snapshot. Results(ctx, group) continues to require all children to terminate. A parent may explicitly call Scope.Cancel to stop the remaining direct children after deciding. This is not automatic cancellation and does not release budget reservations. The new decision sequence fields are intended for newly spawned groups; old persisted groups from the unmerged prototype do not have a backfilled decision history.

## Remote executor and immutable artifacts

Run `go test -v -run TestScientificExecutorScenario ./examples/scientific-discovery`. This separate scenario uses a loopback HTTP execution service, SQLite execution ledger and local artifact storage. It submits 20 (200 in load mode) experiments with duplicate requests, recreates service/client, verifies artifacts and selects the correct optimum. It does not yet connect this executor to the durable parent/child workflow. See src/executor/README.md for the adapter contract and limitations.

## SQL child completion batching

SQL child workers explicitly implement BatchApplier for consecutive plain completions of the same group (up to 32 items and a 1 MiB batch result budget). The adapter atomically commits fenced queue results and one aggregate group update. Stale leases are isolated by the known-rollback fallback; ambiguous infrastructure failures are not automatically replayed. Wait, spawn, effects, duplicate IDs and outbox stores retain isolated Apply. The decision snapshot resolves completions within the same committed batch in submission order. Redis child workers retain isolated terminal Apply. Run `TestSQLChildCompletionBatch` with STEPHARBOR_SCENARIO_LOAD=1 to measure 1,000 children.

SQL batch completion now updates receipt metadata using one bounded CASE statement. The canonical result lookup reads at most 200 IDs per SQL query. Nonempty results missing from the canonical table fail explicitly instead of silently returning empty data.
