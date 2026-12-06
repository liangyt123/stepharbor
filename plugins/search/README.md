# Search policies

Optional, typed and deterministic candidate-selection helpers. The existing
`src/search` owns durable search orchestration; this plugin supplies only
policy functions for callers, including DAG-based searches.

- `Beam`: adaptive bounded frontier, stable scoring order and a less-visited exploration slot.
- `Interleave`: round-robin offers across groups with a limit on accepted candidates.

The application owns scores, equivalence, validation, stopping conditions and
candidate identities. No new worker, database, queue or scheduler is created.
A deferred branch is not a logically invalid branch. See the math-discovery
example for a caller with Lean-specific scoring, and `src/rank` for shared
ranking primitives.

`NewHistory` indexes a caller's durable state snapshot and reports branch visits, repeated fingerprints, direct stagnation and bounded ancestor recurrence. Only caller-observed states enter duplicate tracking. Fingerprints are caller-defined and may be heuristic; scoring and pruning decisions remain application-owned.

`AppendOnce` reconciles deterministic checkpointed DAG expansion IDs (including ambiguous acknowledgments); `AwaitTerminal` seals exhausted node-owned graphs before returning their real result. Neither establishes payload equivalence nor replaces graph execution. Never use the automatic sealing helper with external producers.

`RunGraph` and `RunExpandingGraph` assemble one local application, bind the existing durable node plan, start, submit/create or resume, observe and close. The latter accepts a factory that captures the bound graph handle for checkpointed expansion. No new execution engine is created; callers retain binding versions, node identities, domain plans and report projection.

`RoundNodes` constructs repeated fixed-phase DAGs with independent peers, ordered earlier-phase dependencies and prior-round final-phase feedback. It preserves stable node IDs and leaves input construction and graph execution to the caller.

`Keys[K].Admit` provides local exact-key candidate deduplication, including multiple aliases, without partially registering a rejected candidate. Use it with existing bounded candidate selection; historical scope and semantic validity remain caller-owned.

`JoinBranches` assembles ordered candidate subgraphs with a join depending on their designated tail nodes. The caller owns internal and external dependencies; each tail must cover the required branch outputs. `ExpansionStage` consumes a deterministic checkpoint projection and performs append/seal/no-op using the existing graph handle. No extra checkpoints are introduced beyond the explicit expansion stage.

`IterationPlan` is the shared native DAG adapter for `src/search.Strategy[*S,C,R]`. The input contains only a role, round, candidate index and optional initial state. Plan checkpoints retain the candidate list and state; join reads ordered branch-tail receipts and the plan state, without an extra previous-join dependency. Each candidate may be a single node or a dependent subgraph; optional finalization can depend on earlier verified receipts. The application supplies domain scoring, weighted width, verification and termination. Runtime node failure blocks dependents; a mathematical failure is a normal receipt.

DAG iteration and the existing joined workflow share `src/search.Limits.Next` and `Strategy.Candidates` for stop precedence and bounded generation; their durable execution and failure-delivery semantics remain distinct.
