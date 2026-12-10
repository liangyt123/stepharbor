# Independent durable DAG

[简体中文](README.zh-CN.md)

DAG is a dependency graph over ordinary StepHarbor workflow executions.
It uses the same Worker, Queue, leases, retries, checkpoints and results,
without a coordinator worker, search waves or per-node wakeup events.

## Typed binding

```go
type Task = dag.Task[int, int]
child, err := workflow.Flow(record.RecordOptions{}, "node", "1", func(s Task) int { return s.Input },
    workflow.Compute("sum", func(_ context.Context, s Task) (Task, error) {
        for _, parent := range s.Parents {
            s.Input += parent.Value
        }
        return s, nil
    }))
// Check err.
h, err := stepharbor.BindDAG(app, "diamond", "1",
    dag.Limits{MaxNodes: 100, MaxParallel: 4}, child)
// Check err and start app.
result, err := h.Run(ctx, "graph-001", []dag.Node[int]{
    {ID: "a", Input: 1},
    {ID: "b", Input: 2, DependsOn: []string{"a"}},
    {ID: "c", Input: 3, DependsOn: []string{"a"}},
    {ID: "d", Input: 4, DependsOn: []string{"b", "c"}},
})
// result.Values["d"] == 11
```

`Submit` and `Run` create sealed graphs. `Create` creates an unsealed
graph, `Append` adds a topologically ordered batch, and `Seal` closes
the topology. An unsealed graph can become idle and later accept more
nodes. A graph is done only when sealed and all nodes are terminal.
Expansion is explicit rather than an arbitrary user callback inside the
storage transaction. An external caller must reconcile an ambiguous
Append response using Snapshot before resubmitting. Node IDs are lower-case
ASCII letters/digits, underscore or hyphen, and are unique per graph.
The supplied child workflow is cloned under the graph binding name/version.
Its entry step loads committed parent results in declared order. An initial
`workflow.Compute` can share the same attempt. A retry reads the same
committed parent results again before computing. `workflow.Do` and
`workflow.Transform` preserve the entry checkpoint,
as does setting the plan's inline limit to one.
Bump the binding version if child semantics or input encoding changes.

`Cancel` atomically seals the graph, revokes admitted node fences and
cancels pending nodes. Already terminal nodes remain unchanged. This is
durable cancellation, not a promise to interrupt external side effects.
`Await` observes without driving scheduling. SQL and Redis wake local waiters
after the adapter acknowledges a sealed terminal commit. Both can observe
external commits by polling the run counters. Both load node metadata and
canonical results from the store. A timed-out caller can reattach to the same
logical graph ID.

## Storage contract

`dag.Store` is implemented by `plugins/storage/dagsql` and
`plugins/storage/redis.NewGraphStore`. Both share one transaction domain with
the base queue. CustomStorage can supply an optional Graph implementation.

SQL uses three tables: `<prefix>_dag_runs`, `<prefix>_dag_nodes`,
`<prefix>_dag_edges`. A ready index on nodes replaces a separate ready
table. Redis uses run/node hashes, ordered incoming/outgoing adjacency
lists and per-run ready/position sorted sets inside the existing queue
Lua script. Staged opaque input payloads are moved into the existing
queue when admitted. The queue owns canonical output values. SQL batches
graph inserts, dependency updates after a successful node, and ready-node
admission within the graph transaction. Eligible SQL completions from the same
run share the run lock and refill permits once per transaction. A SQL worker
can keep the lease when it commits a `Next` checkpoint for its own route.
SQL loads ordered parent references in one query. SQL and Redis fetch canonical
results in bounded requests for parent hydration and graph result reads.

Terminal accounting, dependency release, in-flight permit refill and
downstream enqueue commit atomically with the fenced queue transition.
Only the successful parent releases its outgoing dependencies; failure
blocks reachable pending descendants. Independent nodes continue.
A node executes at-least-once attempts under ordinary queue semantics,
not exactly-once external effects. No wave barrier exists.

## Boundaries

- The graph is append-only, with one shared typed child plan per binding.
- Maximum 1000 nodes per run; Redis append payload is capped at 16 MiB.
- SQL outbox mode is explicitly unsupported for graph bindings.
- Parent results must be retained while the graph can consume them.
  Redis DAG results are excluded from ordinary purge until an explicit
  graph retention/release API is implemented.
- Graph node IDs are reserved for the graph worker route. Standalone
  replay and cancellation are not supported; use graph cancellation.
- Do not spawn nested joined workflows through the graph worker; support
  for nested group lifecycle and cancellation is a separate contract.
- No new durable graph-level deadline is imposed. Individual workflow
  timeout/retry policy remains configured through the existing Worker.
- The old experimental Wave DAG API from this feature branch has been
  replaced; no main-branch API is removed.

The same storage contract test and typed binding test run on SQLite,
PostgreSQL, MySQL and Redis with the configured CI service addresses.

SQL applications can use GraphHandle.Submit with gormqueue.Write to atomically commit a sealed graph with domain records, using only the supplied GORM transaction. Redis explicitly rejects this SQL-specific operation. See the automated-testing and deep-research HTTP examples. Scientific-discovery combines the existing adaptive Search with a separately submitted DAG for immutable evidence validation.
