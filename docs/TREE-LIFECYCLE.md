# Durable task-tree lifecycle

[简体中文](TREE-LIFECYCLE.zh-CN.md) · [Application](APPLICATION.md)

**Status: implemented in SQL and standalone Redis.** Use `Handle.Cancel` for root cancellation and `TreeLifecycle` for custom runtime integration.

## Execution and recovery

A root has a stable execution identity. A cancellation record stores its ID, original reason and finished flag, separately from job state and immutable group receipts. A cancelled root does not imply that descendant cancellation has finished.

1. In one backend transaction, validate root identity, record the intent and fence an active root. A failed root keeps its failure state; a completed root rejects cancellation.
2. Enumerate retained groups by parent ID in pages of 64. Cancel each group atomically before visiting every child, including terminal children.
3. Keep acknowledged terminal receipts and join decisions unchanged. Fenced jobs cannot commit another Spawn.
4. Mark the intent finished only after traversal succeeds. If interrupted, restart traversal from the root; group cancellation is idempotent. No durable traversal cursor is stored.
5. The Application starts a recovery service that scans unfinished intents and retries them. Errors are sent to its configured error callback.

Cancellation is bounded per group, not a whole-tree transaction. It cannot reverse external effects or guarantee immediate interruption of a running handler. Repeated requests preserve the first reason. To rerun a cancelled or failed tree, submit a new logical ID; arbitrary checkpoint replay is unsupported.

## Storage and retention

SQL indexes groups by parent ID. Redis maintains a parent-to-group index atomically with Spawn and Release. Traversal reads lineage metadata rather than checkpoint payloads. Group retention rejects release while child-owned groups remain, preserving descendant lineage. Finished cancellation records are retained; automatic intent garbage collection is not part of this contract.

## Verification and limitations

The integration suite exercises interrupted cancellation, terminal intermediate nodes, fenced spawn, identity validation and concurrent spawn/completion/cancellation on SQLite, PostgreSQL, MySQL and Redis. CI also runs race checks. Separate tests for actual process crash/restart, storage faults and large retained trees remain valuable; do not equate an in-process interruption test with a process-crash test.

The direct group cancellation primitive remains available for explicit local cancellation. The root API delegates to the existing execution engine; no second scheduler is introduced.
