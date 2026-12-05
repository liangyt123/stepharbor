# Durable iterative search

[简体中文](README.zh-CN.md)

Search composes a caller's typed Generate / Update / Stop strategy with an
existing child workflow. It reuses the ordinary workflow worker and durable
Spawn/WaitAll/Join. No scheduler, storage or ranking implementation is added.

- A round atomically persists its candidate references and spawns children.
- A join returns ordered typed evaluations, including failed/cancelled receipts.
- The updated domain state commits through a Next transition before another
  round can spawn; generation identifies each distinct group.
- MaxRounds, MaxPerRound and MaxCandidates bound the search. MaxCandidates
  counts issued evaluations, not actual tokens, money, or remote executions.
  For those, use budget.Store from the application/child workflow.
- Stop checks the caller's domain state; empty candidates, exhausted limits
  and timeouts have distinct terminal statuses.
- Timeout preserves the pending group; it does not cancel remote work or
  release reservations. Reconcile explicitly. Groups remain available for
  audit and must be released explicitly after the parent and children finish.
- Callbacks may replay. Keep side effects idempotent and use stable external
  execution IDs. Keep domain history and large evidence in artifact storage
  rather than growing checkpoints without bound.
- Use separate parent/child kinds and the join-aware ChildStore. Parent and
  children share the same durable transaction domain. The current adapter
  accepts SQL transactional Spawn and standalone Redis structured Spawn.

The search package deliberately does not implement a scientific model,
beam policy, scoring function, retry scheduler, or artifact/budget lifecycle.
See examples/scientific-discovery for domain strategies.

Typed fan-out uses `orchestration.SpawnWait`, shared with recursive workflows. The helper prepares children and chooses the atomic spawn contract; it does not introduce another scheduler.
