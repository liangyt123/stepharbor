# StepHarbor Orchestration Guide

从主 Skill 拆分的完整编排规范。

## Design and inspect non-trivial orchestration

For multi-step, parallel, recursive, durable, externally effectful or dynamically expanding business flows, do not jump from the API table directly to implementation. First write down the business states and invariants, the success/partial-failure policy, retry and idempotency contract, cancellation and compensation behavior, join condition, budget, and terminal condition. Sketch the intended business stages before choosing Flow, FanOut, Tree, Search or DAG. If any of these rules are unknown and materially affect correctness, ask rather than inventing them.

When source architecture needs to be inspected, run the audit tool from the exact pinned StepHarbor source against the application root. For a cached module source:

    APP_ROOT="$PWD"
    STEPHARBOR_DIR="$(GOWORK=off go list -mod=readonly -m -f '{{.Dir}}' github.com/liangyt123/stepharbor)"
    (cd "$STEPHARBOR_DIR" && go run ./tools/architecture-audit -root "$APP_ROOT" -focus path/inside/application -output "$APP_ROOT/stepharbor-reports/architecture")

Read the generated `.overview.mmd`, `.callflow.mmd`, `.md` and `.json` before proposing structural changes. The overview is derived from active package imports; the focused call-flow groups statically resolved cross-file calls. It is not the business DAG, actual runtime order, or proof that every branch executes. Source analysis cannot know the exact topology produced from runtime data or LLM output. For dynamic generation, inspect the planner input/output schema, deterministic graph validation/admission, parent evidence, budget, versioning, recovery and seal/termination rules. Never describe a source call graph as a runtime-generated DAG.

Treat complexity, fan-out, overlap, forwarding and unresolved dispatch as review evidence, not automatic refactoring instructions. Recommend optimization only with source locations and a concrete maintainability or correctness reason; preserve business semantics and validate the change with scenario tests.

### Dynamic topology rules

- Use a declared Flow when the stage order and branches are known before execution; use FanOut for one bounded batch, Tree for recursive child work, Search for bounded iterative candidate evaluation, and DAG when nodes have multi-parent dependencies or the graph must be extended.
- For an incrementally built DAG, create it open, append only schema-validated nodes with stable IDs and valid dependencies, enforce MaxNodes/MaxParallel and domain budgets, then Seal when planning is complete. Dependencies must refer to existing nodes or earlier nodes in the same append batch; do not rely on implicit ordering or arbitrary model-generated code.
- Treat LLM/planner output as an untrusted structured proposal. Deterministically validate node kinds, input schemas, dependency references, duplicate IDs, budgets, and terminal conditions before admission. Reject invalid or over-budget topology; do not silently repair business meaning.
- Persist the accepted topology and the planner/version/context identity needed to explain it. On retry or recovery, resume the accepted plan rather than asking a model to invent a different graph for the same durable run. External side effects still require stable idempotency keys and reconciliation.
- Test partial failure, blocked descendants, duplicate append, restart before/after Seal, and the exact join/termination policy. A source call-flow diagram cannot prove the runtime-generated topology is correct.
