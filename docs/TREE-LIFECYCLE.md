# Tree lifecycle design

[简体中文](TREE-LIFECYCLE.zh-CN.md) · [Application](APPLICATION.md)

**Status: proposed, not implemented.** Standalone task cancellation and direct group cancellation remain the implemented contracts.

## Objective

Cancel a finite dynamically spawned tree, including descendants of a completed or failed intermediate parent. Preserve immutable terminal receipts and the acknowledged results of already completed work. A cancellation request must survive a process crash. Do not introduce a second workflow scheduler.

## State and identity

Keep job state, group decisions, and cancellation progress separate. A durable cancellation record owns a root execution ID, reason, phase, and bounded traversal frontier. Its phases are requested, draining, and finished. Do not overload job cancelled to mean that every descendant is terminal.

Each root execution has a distinct stable identity. Recovery from a cancelled or failed tree is an explicit new execution with a new logical ID and input; do not replay an arbitrary failed checkpoint while retaining its old child group receipts. A normal process restart is different: existing lease expiry and checkpoint recovery continue the same execution.

## Cancellation protocol

1. In one backend transaction, establish the root identity, persist cancellation intent and revoke the active root fence. For an already failed root, retain its failure and allow descendant cleanup. A completed root is not rewritten; cleanup of its outstanding descendants must be an explicit separate operation.
2. Traverse all retained groups belonging to the fenced node, not only the group in its current WaitKey. A child that has already completed or failed may still have descendants from an early decision or timeout.
3. For each group, reuse the existing atomic direct-group cancellation operation. It fences active children and records their cancelled receipts in the same transaction. Never overwrite successful, failed or cancelled terminal receipts.
4. Persist progress and traverse every member, including terminal members. Once a node is terminal or its fence has been revoked, it cannot commit a new Spawn; enumerate its child groups only after that boundary. Repeated processing of a frontier entry must be safe after an ambiguous commit.
5. Mark the cancellation finished only when the persisted frontier is exhausted. An interrupted caller may see draining; a process restart must resume unfinished cancellation records through the existing Engine lifecycle.

Do not attempt an unbounded transaction or Lua script spanning an arbitrary tree. Use bounded per-group operations with a durable frontier. Cancellation may take time; it cannot undo already committed external effects or guarantee immediate termination of a running handler.

## Storage and retention

SQL needs an indexed parent-to-group lookup, with consistent job/group lock ordering and retry handling for deadlocks. Redis needs a parent-to-group index maintained in the same atomic Spawn and Release operations; do not scan the entire groups hash. The existing child receipt mechanism remains authoritative.

Retention must not remove an edge needed for cancellation traversal. Before releasing group membership, establish descendant quiescence or retain a minimal durable lineage record. Direct-group completion alone is insufficient. Bound frontier batches and avoid loading checkpoints or artifact bytes for traversal.

## Validation gates

- Root cancellation races with Spawn and with completion; stale fences cannot commit.
- Cancel ready, running and waiting nodes across three or more levels.
- Include an early-decision or timed-out parent with unfinished descendants.
- Preserve successful and failed receipts, including their decision order.
- Crash after intent, after a group cancellation, and before frontier acknowledgement; restart and finish.
- Retry a duplicate cancellation without changing its reason or duplicating receipts.
- Test retention concurrent with cancellation and reject forged callbacks.
- Start a fresh recovery execution without overwriting old receipts.
- Run all cases on SQLite, PostgreSQL, MySQL and Redis, plus Race and bounded wide-tree load checks.

## Related API consolidation

Application Handle should delegate to a single tree lifecycle contract rather than inventing cancellation semantics. Keep the existing direct-group primitive for internal orchestration and explicit partial cancellation. Avoid a full-tree hot-path root lock or a separate scheduler. Measure the added lineage/index overhead before choosing a storage representation.
