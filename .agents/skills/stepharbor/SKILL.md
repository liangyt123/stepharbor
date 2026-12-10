---
name: stepharbor
description: Develop Go applications with StepHarbor using the pinned public contracts, typed execution APIs, optional plugins and focused validation. Also use for framework maintenance, performance investigation and configured service operations.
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

For improvements that need investigation, from a defect or a confusing API
to an architecture change, use the [iteration guide](references/iteration.md).
Choose evidence that fits the goal and use the results to decide what to change
next. For timing, resource use or scaling, also use the
[performance investigation reference](references/performance.md).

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

For complex, parallel, recursive, durable or dynamically expanding workflows,
establish business invariants, failure policy, retries, idempotency,
cancellation, joins, budgets and terminal conditions before implementation.

See [the detailed orchestration guide](references/orchestration.md)
for API selection, dynamic DAG admission, recovery and architecture review.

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
