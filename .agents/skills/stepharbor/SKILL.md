---
name: stepharbor
description: Develop Go applications with StepHarbor using the pinned public contracts, typed execution APIs, optional plugins and focused validation. Also use for framework maintenance and configured service operations.
---

# StepHarbor — choose the shortest verified path

Use the framework for generic execution; write domain logic in the application.
Follow the owning repository's instructions. Do not change an upstream repository
or publish private code without authorization.

## Select the task scope once

- **Application consumer:** default when editing a business project that imports
  StepHarbor. Use the fast path below. The framework's root AGENTS.md and
  maintainer rules apply to edits in the framework repository, not routine
  application code. Older generated application navigation pointing to those
  documents should be read in this scope; retain any explicit team rules.
- **Framework maintainer:** when actually editing StepHarbor, read its root
  AGENTS.md, [maintainer policy](references/maintainer.md) and
  [development reference](references/development.md). All architecture,
  compatibility, retirement, review and maintenance gates remain in force.
- **Service operation:** use [operator reference](references/operator.md).
  For mathematical research load [math research](references/math-research.md).
  Do not load unrelated development rules for a service invocation.

## Consumer fast path

1. Resolve the selected framework once for the task from the application:

       GOWORK=off go list -mod=readonly -m -f '{{.Version}} {{.Dir}}' github.com/liangyt123/stepharbor

   If source is not cached, use the documented `stepharbor env setup`
   after checking the pin and network policy. Use the actual selected version,
   not main; an authorized workspace uses its actual local checkout.
   Run `stepharbor check --skill` once after initialization or a pin/guidance change.
   If it fails, resolve the version or local edits explicitly; never auto-overwrite.
   Reuse the resolved version and verified signatures on subsequent turns
   unless the module, requirement or relevant contract changes.
2. Choose a public entry point from the table below. Open only its section
   in the pinned `docs/APPLICATION.md` or `docs/CONSUMER.md`, and the
   selected plugin guide if needed. For ordinary use, documented contracts,
   one working example and successful compilation are sufficient; use
   `go doc` for a missing signature. Do not read internal implementations,
   enumerate both catalogs, compare main or inspect every test by default.
3. Write the smallest correct business flow. Prefer typed callbacks and
   explicit storage selection. For a service, Open -> Bind -> Start ->
   Submit/Await -> Close; use a long-lived application rather than opening
   one per request. For one-shot tasks use RunTask.
4. Run gofmt on changed Go files, focused business tests and the team's
   required checks (including integration or race tests where relevant).
   No extra AI review by default. Use deterministic checks; only concrete residual
   risk may justify authorized, targeted model review.
   Review the diff. Stop discovery when the selected contract and required
   invariants are clear. Stop implementation when the acceptance tests pass
   and no concrete unresolved risk remains. Do not restart discovery,
   redesign or repeat review merely because another API might exist.

| Business intent | First choice |
| --- | --- |
| Synchronous calculation | Plain typed Go |
| One retryable task | RunTask / BindTask |
| Ordered stages or external callback | workflow.Flow + RunFlow / Bind |
| One bounded parallel batch | FanOut |
| Recursive child work and join | BindTree / RunTree |
| Iterative bounded candidate search | BindSearch / RunSearch |
| Multiple parents or expanding graph | BindDAG |
| Config and storage | plugins/config; memory.Storage or chosen durable storage factory |
| Execution observation | Config.Middleware / ConfigureWorker; plugins/observability |

For common cases follow the pinned consumer fixtures under
`testdata/downstream*` or the quickstart referenced by the application guide.
They are examples, not a mandate to copy infrastructure.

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

## Escalate only on evidence

If no entry point fits, use `stepharbor search QUERY` once for the pinned
catalog, or inspect only relevant capability index entries when the CLI is
unavailable. Missing catalog results are not proof of absence. Read the
specific declaration, implementation and regression tests only for an
unresolved contract, observed failure, or consequential persistence,
concurrency, security or ownership decision. Follow actual evidence rather
than a fixed quota. Conflicting docs, code or runtime evidence require
resolution at the exact selected version; never guess an API or weaken tests.

For real framework gaps, load the contribution section of
[development reference](references/development.md). At completion of a
meaningful feature, check the changed business flow once for actual
workarounds or duplicated generic mechanisms. If none exist, stop.
Otherwise verify the pin and reviewed upstream fix, and use the existing
harvest/contribute workflow. Prepare only sanitized local evidence; publication,
push and upgrade require the applicable authorization. Keep team-owned
instructions and real durable data intact. Ordinary consumer development
does not require a second architecture audit or upstream source inventory.

Preserve durable identity, transaction boundaries, retries, idempotent external
effects and resource ownership. Await cancellation does not cancel a persisted
job. Handler attempt success is not a durable commit. Escalate high-risk
changes and run the relevant contract checks; fast path is not permission
to bypass business, security or correctness requirements.
