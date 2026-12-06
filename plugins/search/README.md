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
