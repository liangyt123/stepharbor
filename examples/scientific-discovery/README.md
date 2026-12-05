# Scientific discovery scenario

This example searches a deterministic objective in parallel and verifies the optimum. It uses the real durable parent/child queue, not an in-memory WaitGroup. The test is the runnable example: `go test -v ./examples/scientific-discovery`. Set STEPHARBOR_SCENARIO_LOAD=1 for 1,000 child experiments; configure the dedicated SQL test DSNs described in examples/SCENARIOS.md for PostgreSQL and MySQL.

The parent atomically persists a Wait and spawns children. Separate child workers evaluate candidates, atomically record results, and wake the parent when all children terminate. The scenario recreates the adapter after spawn to exercise persisted state across restart. A real model/executor may replace the deterministic objective; this is not an autonomous scientific discovery system.

## Current limitations

SQL and standalone Redis, WaitAll only. Child workers must use the opt-in ChildStore and a dedicated workflow kind; ordinary workers must not claim those kinds. Parent and children share one SQL transaction domain. Terminal failures count toward completion; terminal child replay is disabled through ChildStore. Deadline does not cancel children. Direct-child Scope.Cancel is supported; recursive cancellation, budget, GPU sandbox and artifact store are not yet implemented. Groups and receipts have no automatic retention yet. Redis parent spawn uses the structured Outcome.Spawn field; normal Redis workers still use existing Apply. Child workers must use orchestration.Redis.ChildStore(), which deliberately does not expose the ordinary BatchApplier. Configure STEPHARBOR_REDIS_TEST_ADDR for the Redis scenario. Results are copied into the orchestration ledger; keep payloads bounded.

## Explicit cancellation

`orchestration.Scope{Group: group}.Cancel(ctx, store, "operator cancelled")` revokes ready/running direct children and persists terminal cancellation receipts in the same transaction. Previously completed children keep their results; repeated cancellation returns zero. WaitAll counts cancelled children and wakes the parent when the group terminates. Worker renewal/commit fences reject revoked leases, but a remote operation already in progress may continue until its own cancellation protocol stops it. Nested descendant scopes are not automatically cancelled, and deadline expiry does not automatically call Cancel. The cancellation operation is bounded to 1,000 direct children. Keep using dedicated child workers.
