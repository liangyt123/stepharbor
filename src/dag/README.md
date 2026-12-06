# Durable dynamic DAG

`stepharbor.BindDAG` adds an opt-in dependency graph on top of the existing
transactional search/fan-out/join engine. It does not replace Workflow or add
a second runtime, queue, database or worker implementation.

## Example

```go
type Task = dag.Task[int, int]

child, err := workflow.Flow("sum-node", "1", func(t Task) int { return t.Input },
    workflow.Transform("sum", func(_ context.Context, t Task) (Task, error) {
        for _, p := range t.Parents {
            t.Input += p.Value
        }
        return t, nil
    }))
// Check err.
h, err := stepharbor.BindDAG(app, "diamond", "1",
    dag.Limits{MaxNodes: 100, MaxParallel: 4, WaveTimeout: time.Minute},
    nil, child)
// Check err, start app.
result, err := h.Run(ctx, "graph-001", []dag.Node[int]{
    {ID: "a", Input: 1},
    {ID: "b", Input: 2, DependsOn: []string{"a"}},
    {ID: "c", Input: 3, DependsOn: []string{"a"}},
    {ID: "d", Input: 4, DependsOn: []string{"b", "c"}},
})
// d = 11. Parent outputs arrive in declared dependency order.
```

Pass a replay-safe expansion callback in place of nil to append nodes
after a fully joined wave. It receives the graph records and current wave
records as read-only inputs. Dependencies must refer to already-declared
nodes, including nodes declared earlier in the same batch. This invariant
prevents cycles without a separate graph dependency. A logical node is
executed once per graph, subject to existing at-least-once attempt semantics.

## Semantics and limits

- The parent checkpoint contains the graph and completed results. Ready
  nodes are dispatched in declaration order, up to MaxParallel. A wave
  waits for all its children; it is not edge-triggered per child.
- Multiple dependencies must all succeed. Failed/cancelled parents block
  dependent nodes transitively; unrelated nodes continue. Converged means
  all nodes are terminal, not that every node succeeded. Inspect statuses.
- Expansion is atomic with the updated parent checkpoint. Child spawn
  is atomic with parent waiting using the existing fenced join transaction.
  Failed/retried callbacks must not cause external non-idempotent effects.
- MaxNodes is 1–1000, including blocked nodes. MaxParallel must not exceed
  MaxNodes. Use artifact references instead of large values in checkpoints.
- On timeout the result includes the pending IDs. Timeout does not promise
  that their external effects stopped. Use the existing cancellation
  mechanisms where supported.
- Rebind identical workflow names, versions, limits and behavior on
  restart, then Await using the original logical ID; bump the version
  for incompatible changes.
- This first version supports append-only topology and one common typed
  child workflow per graph (the child may route internally). External
  graph mutation, arbitrary edge insertion, per-node scheduling without
  wave barriers, node-specific cancellation, graph compaction and
  arbitrary heterogeneous workflow bindings are not implemented.

## Incremental receipt foundation

SQL and Redis join adapters expose `orchestration.ReceiptReader`.
`ReceiptsAfter(ctx, group, cursor)` returns terminal receipts in commit
sequence, the new high-water cursor, and whether every member is terminal.
Re-reading a checkpointed cursor is safe; later terminal results never
modify the one-shot `Decision` snapshot. The cursor is group-specific and
must be committed atomically with its consumed graph state.

For opt-in groups with policy `WaitProgress`, each committed receipt
also publishes an immutable event for its preceding cursor, transactionally
with the receipt. `group.ProgressWait(cursor)` returns the corresponding
wait (cursor zero is the original spawn key). A completion before the
wait is installed is retained in the existing event inbox; a completion
after installation wakes the job. The original group deadline is never
extended. Batched terminal accounting emits the intervening cursor events.
The initial Decision still freezes at the first terminal receipt.
Other join policies do not emit these additional events. This opt-in
mechanism costs up to one event per member; consumed or skipped events
follow existing parent event retention.

BindDAG still uses WaitAll waves. Progress waits provide safe repeated
notification for **one group**; a coordinator that waits for progress
from any of multiple active groups still needs a separate multiplexed
notification contract. It must retain global in-flight limits, immutable
node identities, group deadlines, cancellation fencing and terminal
receipt consumption across restart. Do not poll via an unbounded Next
loop or invoke blocking waits from worker handlers.

## Independent event-driven storage (development)

The new `dag.Store` contract and `src/dag/sql` adapter provide an
independent, append-only graph with three tables: `<prefix>_dag_runs`,
`<prefix>_dag_nodes`, and `<prefix>_dag_edges`. The pending node's opaque
initial queue job is staged until all parents succeed and a graph permit
is available; queued/blocked nodes no longer retain the staged payload.
The ordinary queue owns execution attempts and canonical results.

`Create`, `Append`, and `Seal` are atomic graph operations. Append only
accepts dependencies on previously declared nodes (including earlier
entries of the same batch). The graph remains extendable while unsealed,
even if temporarily idle. A sealed graph is done when every node is
terminal. `WorkerStore` wraps the existing queue's fenced Apply/Fail:
a terminal transition, direct dependency release or descendant blocking,
permit refill and downstream enqueue commit together. No join receipts,
coordinator job, or event notification are needed for scheduling.

The graph store is currently a low-level SQL implementation; `BindDAG`
still uses the older wave adapter. Use dedicated worker routes for graph
nodes; never execute or replay them through the unwrapped queue. A graph
node's immutable parent references are resolved via `Parents` and the
existing queue ResultReader, not by running user code in the transaction.
Retain parent results until all consumers have finished. Explicit graph
cancellation, node replay, typed binding and Redis implementation are
not yet provided. SQL outbox mode is explicitly rejected in this first
implementation. Redis must implement the same graph contract inside the
existing queue Lua transaction, including fence validation, not as a
second independent Redis transaction.

### Redis backend

The Redis adapter is `queue/redis.NewGraphStore`. It implements the same
independent contract using graph run/node hashes, ordered incoming and
outgoing adjacency lists and per-run ready/position sorted sets. Terminal
updates and downstream enqueue use the existing fenced queue Lua script,
including its staged-write key-type validation. Graph inputs are passed
as binary arguments; an append is capped at 16 MiB. Redis graph results
are excluded from ordinary completed-job purge until an explicit graph
retention contract is implemented. SQL currently has no such purge path.
The shared TestIndependentDAG contract runs against SQLite, PostgreSQL,
MySQL and Redis when their test service environment variables are set.
