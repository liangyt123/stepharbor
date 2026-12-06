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
