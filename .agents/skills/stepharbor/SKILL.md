---
name: stepharbor
description: Framework-first development of Go business applications using StepHarbor. Use for every feature, refactor, example, architecture review, integration or optimization in a StepHarbor project, including workflows, DAGs, search, agents, research, matching, batching, persistence and resource control. Reuse existing core and plugins, reduce code and complexity, and enforce Go formatting before every commit. Also use for operating configured StepHarbor capabilities through CLI or MCP.
---

# StepHarbor — framework-first development

StepHarbor is the foundation of business execution, not an optional dependency around a second application-owned engine. Introducing it must reduce the code and concepts needed to express business intent.

**One execution foundation. Compose existing capabilities. Write only domain logic.**

For development, read [development reference](references/development.md), inspect the actual repository/version and apply the following rules before editing. For service operations, read [operator reference](references/operator.md) instead.

## Mandatory entry gate

Apply root AGENTS.md before every new development task or delegated task. Use native repository instruction and Skill loading where supported; otherwise read the files explicitly. For API-only edits, fetch them at the actual target ref before mutation. Missing guidance is a blocker, not permission to proceed.

## Framework and downstream ownership

Apply the same engineering principles to framework maintenance and downstream business development. Read the application repository's instructions as well as this Skill at the actual framework revision. Resolve framework-relative paths from the framework checkout, not the application's working directory or a copied Skill directory. Use existing Git and Go workspace mechanisms for joint development; see the framework's `docs/DEVELOPMENT-WORKSPACE.md`. Keep separate Git permissions and release identities. Business AGENTS.md remains team-owned: init may append missing StepHarbor navigation, never replace existing rules or duplicate a custom reference. Skill sync is explicit and must preserve local modifications by rejecting conflicts; it does not edit business instructions. Modify a framework capability, its metadata and tests at its owner; maintain application capabilities and retirement obligations in their owning repository. Scale local catalogs and mechanical checks to demonstrated need, not a mandatory directory layout. Do not send private business code to upstream or change another repository without authorization.

**Agent-driven upstream contribution:** At the start of a downstream task, inspect existing local contributions and retirement obligations when relevant. After meaningful implementation, actively look for framework workarounds, missing capabilities, defects and reusable rules, even if the developer did not ask to contribute. Compare the exact pin and reviewed upstream code; reuse or migrate when the fix already exists. The agent prepares sanitized proposals and generic patches/tests in the owning repository, not a human-filled form. Follow the development reference's contribution workflow. Do not copy private code or publish, push, merge or upgrade without the applicable authorization. Public submission is denied by default; only the downstream owner may set repository-local contribution grants and deny markers. Check the separate framework checkout's complete proposed history with contribute patch-check before any public push, then review the exact head and provenance; a scanner is not proof of privacy or an OS security boundary. Keep a workaround until the actual replacement passes consumer acceptance.

**Optional environment isolation:** A capability must not impose an unused storage driver, native compiler, language runtime or external service on unrelated callers. Check the actual build dependency closure, selected build profile and real runtime behavior; an import, manifest or successful cross-compile alone is not evidence of runtime readiness. Reuse native package and environment managers rather than implementing another installer. Keep diagnostic reports local and review them before sharing.

## Required development sequence

1. Identify domain inputs, rules, decisions, effects, results and invariants. Separate these from generic execution mechanics.
2. Apply the architecture acceptance gate below. Inventory relevant root APIs and core packages. Discover core and plugins with `python3 scripts/plugin_catalog.py --find 'keywords'` or inspect `src/capabilities.json` and `plugins/catalog.json` at the exact target ref; read only relevant manifests, documentation, optional scoped SKILL.md, source and tests. Map each requirement to an existing capability or a concrete framework gap. Verify signatures rather than inventing APIs.
3. Choose the smallest sufficient execution model. Prefer the application facade, then existing plugins and core primitives. Pure synchronous business computations can remain plain Go functions.
4. Implement with responsibility-first reuse: replace demonstrated semantic duplication with equivalent existing contracts and remove proven superseded paths, state fields, flags, adapters and dependencies. Preserve independent boundaries. Do not copy example infrastructure.
5. When a genuine gap exists, extend the closest existing contract. Put execution invariants in core, reusable policy/integration in an existing plugin, and business meaning in the application. A new public API or plugin needs a concrete independent purpose and a simpler caller, not merely a renamed helper.
6. After implementing the feature, perform the mandatory capability harvest below. Reuse or extract eligible capabilities and simplify the actual caller before declaring the feature complete.
7. Format, test and review the actual diff before committing. Explain what became simpler and identify remaining limitations.

## Autonomous review-fix loop (maximum three rounds)

Review is risk-driven, not a mandatory ceremony. Complete a coherent implementation unit without interrupting it for repeated model reviews. Always inspect the final diff, format, and run relevant deterministic checks. These are not independent review rounds.

- Low risk: documentation, formatting, isolated fixes with a clear regression, and mechanical caller migrations can use zero independent rounds when checks cover the changed behavior.
- Moderate risk: internal refactors and ordinary features use focused contract tests; review only when uncertainty, test gaps, unexpected failures or substantial complexity justify it.
- High risk: changes to concurrency, transactions, durable recovery, cancellation, security, data ownership or cross-module execution contracts require a targeted independent review of the affected invariants after a coherent unit is implemented.

Choose the relevant perspectives, not every role by default. Use the existing read-only Self-CI target only when useful and an authorized model is configured; otherwise examine the risky boundary directly. Verify every finding against actual source, callers, contracts and tests; repair confirmed defects and dismiss disproved findings. Retest the repair. Repeat only for a concrete unresolved risk or a material change introduced by the repair. Zero to three rounds per task are allowed; three is a ceiling, not a target. Report unresolved risks and actual checks, never invent findings or approval evidence. Do not send source to an unauthorized provider or introduce review tokens, manual gates or separate review frameworks. Human review belongs at the PR stage.

## Parameter-first API convergence (mandatory)

Start from the existing canonical business entry point for the capability, not merely the closest implementation. Trace every proposed public type, constructor, interface, wrapper, mode or execution path from the real caller to its owning generic API. Prefer direct reuse, then typed policies or minimal extensions of that entry point; a separate abstraction requires a demonstrated independent responsibility or incompatible invariant. Backends, refresh, batching and admission policies should be parameters where their semantics permit. Migrate actual callers and remove superseded unpublished entry points; moving duplication into a plugin or adding another facade is not convergence.

Prefer behavior selected at construction with typed policies and explicit defaults, not string modes, speculative interfaces, cross-product boolean flags or repeated forwarding layers. Keep one authoritative owner of each state transition, resource lifetime and execution mechanism. Do not introduce runtime allocation, locking or dynamic dispatch on existing hot paths without a justified need and appropriate checks. Configuration must reject invalid combinations; the same operation must keep consistent semantics. If ownership, cancellation, disposal, security or error behavior cannot be expressed safely by the existing contract, keep that boundary rather than forcing superficially uniform signatures. For example, a cached immutable value may be returned directly; an owned live resource needs a borrow whose lifetime prevents deletion during use. A raw Get must not bypass that guarantee.

During implementation and final diff inspection, challenge every newly exported API and intermediate layer against these alternatives. Verify real source and failure/performance implications, not just similar names. Count net public entry points, production LOC, state and execution owners for the whole change. Remove superseded unpublished paths, adapters and flags in the same change; protect released contracts and real user data. Report any necessary additional boundary and its concrete invariant in the PR, not in a separate manual approval process.

## First-use usability (mandatory)

Usability is a primary framework design goal alongside correctness, safety, cohesive ownership and maintainability. Optimize the actual path from intent to working results for human developers, AI agents and operators, not just the internal implementation or its LOC. Never conceal consequential choices, ownership obligations or trust boundaries.

- Human developers: one recommended entry point per common business responsibility, minimal safe required inputs, documented defaults and progressively discoverable typed policies. Business callers express intent rather than queue, worker, persistence or transport coordination. Prefer simplifying the existing contract to adding a convenience wrapper.
- AI developers: discover the recommended capability, signature, constraints and working example through the existing indexes and owning guide. Use precise names, consistent patterns and actionable errors; avoid requiring broad source exploration or repeated context loading for routine use.
- Operators: use existing lifecycle, configuration, CLI and service contracts to make setup, startup, observation, shutdown, failure diagnosis and supported recovery straightforward. Document prerequisites, safe defaults, required cleanup and unsupported modes; do not obscure deployment or security choices.

For each affected public capability, follow the owning guide to a representative executable path. Compare the same business intent before and after: caller code, required configuration, concepts and decisions, competing entry points, discovery steps and operational commands as applicable. Verify signatures, defaults, errors, cleanup and advanced options with actual tests or examples. For AI context or startup improvements, measure relevant bytes/tokens or steps when practical; do not claim measured gains without evidence. Update affected examples and existing guides (both languages where provided). If a common path remains difficult, identify the concrete gap instead of adding more documentation or wrappers. Apply proportionally within normal development and deterministic validation; no separate review gate or scorecard.

## Maintain the development infrastructure

Treat a verified defect, repeated integration difficulty or review miss as feedback for the existing owner. Fix the code first. Add a focused executable regression for mechanical invariants; update the owning contract and examples when behavior changes; update the capability index only when discovery changes; adjust a general Skill rule or existing Self-CI role only if the defect exposes a reusable engineering principle. A case-specific workaround is not a global policy.

AGENTS.md is the concise mandatory entry and invariant summary; this Skill owns detailed design and review rules; the development reference owns practical procedures and examples. Prefer native instruction and Skill loading; avoid duplicated policy or repeated context injection. Load capability-specific sources and tests on demand. When risk warrants independent review, Self-CI proposes evidence-backed findings; the developer verifies, fixes and retests within the three-round ceiling. Use the existing pre-commit and CI checks for objective invariants. No extra manual approval, review framework or standalone proof-of-review artifact. Retire obsolete instructions and code when their replacements are accepted. Judge the change by simpler real callers, fewer competing entry points, verified behavior and maintained failure boundaries, not the number of rules written.

## Responsibility-first architecture (mandatory)

Correctness and safety > cohesive responsibility and dependency ownership >
semantic reuse > API simplicity > LOC. Lower-priority goals never override
higher-priority constraints. The goal is to eliminate accidental duplication,
not necessary complexity. Existing independent boundaries are retained unless
concrete evidence justifies a change. A single consumer is not evidence of an
unnecessary module; a second consumer is not sufficient evidence for extraction.

Before adding, merging, relocating or retiring any package or public boundary,
record a proportional decision in the existing architecture review or PR:
- Responsibility and explicit non-responsibilities; the authoritative owner of
  state, execution, protocol, lifecycle and trust policy.
- Actual callers, dependency direction and target boundary; compare the existing
  contracts and failure modes, not package names or syntactic similarity.
- Evidence of duplicated semantics or a real missing capability; distinguish
  transport serialization, boundary validation, independent verification and
  client-side reconciliation from duplicate scheduling or state ownership.
- Retain, reuse, extend, extract, merge or retire, with alternatives and reasons.
  Merge/retire only if the replacement preserves relevant observable behavior,
  safety, recovery, idempotency and dependency invariants.
- Required contract, negative and integration tests; record missing evidence as
  a blocker. Do not claim the review passed solely from a hook, CI, LOC or
  reduced package count.

Use proportional design analysis for isolated changes and full boundary analysis for substantial changes; independent review follows the risk policy above.
No automatic merging, deletion or relocation based on LOC, file counts, name
similarity, or an unqualified instruction to converge. A narrow dependency check
guards documented direction; it cannot decide cohesion or equivalence.

## Architecture acceptance before implementation

For substantial changes, perform this short design review before writing
production code; a small isolated bug fix needs only the relevant checks.
Do not create a second planning document or boilerplate checklist for every edit.
Record the decisions in the working plan or PR.

- Compare the target ref with current main and inspect relevant root/core APIs,
  plugin implementations and actual example call sites. A stale branch is not
  evidence that a capability is missing. Check compatibility before syncing;
  do not merge main or unrelated changes without reviewing the diff.
- Trace the complete input -> domain decision -> execution -> durable result
  path. Assign each responsibility to its existing owner and identify concrete
  gaps. Show the intended minimal application call before introducing generic
  infrastructure. Fix the smallest demonstrated framework gap first; do not
  implement a full generic loop, scheduler, adapter or sandbox in the
  application just to extract it after it works.
- For a demonstrated generic infrastructure gap, search and evaluate mature
  open-source components before implementing it in-house. Prefer existing
  framework capabilities first, then standard-library or existing dependencies,
  then suitable maintained external libraries. Compare real contracts, licenses,
  supported versions, maintenance/security posture, transitive dependencies,
  concurrency, cancellation, ownership and failure semantics. For hot paths,
  compare representative benchmarks (throughput, tail latency, allocations and
  memory under the intended concurrency); do not equate a project's advertised
  benchmark or popularity with fitness. Use a simple implementation when it
  meets the requirement better. Record why a library is selected or rejected
  and why custom implementation is necessary, with evidence proportional to
  risk. External components own generic primitives; StepHarbor retains its
  orchestration, state-transition and lifecycle contracts. Prefer direct
  composition; introduce adapters only for a real semantic or substitution
  boundary. Do not duplicate a library's scheduler, cache, queue or other
  mechanism merely to wrap it, and remove superseded implementations once
  acceptance passes. Do not add dependencies or bypass correctness, resource
  bounds or isolation solely to improve a microbenchmark.
- Establish one authoritative contract for structural fields and constraints.
  Prefer existing schema generation and typed DTOs; inspect their actual
  support and dependency direction before extension. Keep domain semantics,
  state-dependent validation and independent safety verification explicit.
  Advertised schemas, validators, examples and catalog limits must agree;
  exercise positive and negative cases through the actual registered boundary.
- Trace state and data ownership. Avoid mirror DTOs, input/output mixing,
  repeated in-process JSON conversions and copying authoritative parent
  results. Serialization at transport and durable checkpoint boundaries,
  replay validation and independent verification are not redundant.
  Durable identity must bind the actual backend/deployment and relevant
  contract, not merely the model or a human-readable endpoint.
- Compare expected application and whole-repository production changes,
  public API, dependencies and state/execution owners. New capability can
  justify growth; moving code is not a reduction. Keep domain-specific
  logic local when extraction has no demonstrated benefit.
- Define concrete end-to-end acceptance and a stopping condition before
  implementation. Batch coherent edits and run fast contract checks before
  expensive integration. Reuse content-addressed build layers where safe.
  Stop adding features or making cosmetic LOC reductions while an essential
  validation gate is failing; diagnose the failing boundary first. Do not
  repeatedly cancel meaningful integration runs for speculative edits.
  Reopen the design only for a demonstrated gap, failure or changed requirement.

## Non-negotiable design rules

- Never duplicate framework-owned queues, workers, scheduling, retries, checkpoints, leases, callbacks, joins, DAG admission, cancellation, resource permits or durable execution state.
- Do not build a manual role dispatcher, polling loop, dependency builder, budget ledger, HTTP client, cache or knowledge store when an existing framework contract satisfies the requirement.
- Avoid pass-through wrappers, mirror DTOs, duplicate candidate/result data, multiple sources of truth and speculative interfaces. Prefer direct typed composition. Do not force an inappropriate abstraction just to use the framework.
- Extend an existing plugin before adding another. A plugin must remove actual duplication or provide an independent integration boundary. Core must not depend on domain-specific plugins.
- Unpublished experimental functionality has one evolving design. Delete superseded implementations, use new version/run IDs for incompatible experimental checkpoints, and do not retain compatibility or migration machinery unless explicitly required. Protect released contracts and real user data; never delete stored data simply to reduce code.
- Preserve idempotency, transaction boundaries, cancellation, bounded work and actual verification. Do not trade correctness or safety for fewer lines.

## Mathematical research: native library first

For math-discovery development or operation, read [mathematical research reference](references/math-research.md) before choosing an implementation or submitting a research task.

- Mathlib/Lean own mathematical types, notation, definitions, elaboration, theorem retrieval and proof checking; SageMath owns exact computational mathematics. StepHarbor owns execution, dependency orchestration, resource control, search and evidence management. Do not reimplement external mathematical libraries or grow a Go DSL one mathematical concept at a time.
- Prefer a native backend operation when it is actually available and safe; inspect the pinned backend version and the registered capability contract first. A narrow typed adapter is acceptable only for an explicit boundary or compatibility need. Record its exit condition; do not silently fall back from isolated native execution to a trusted host process.
- User intent is natural language. The agent constructs the mathematical data, statements and experiments. Do not require users to transcribe JSON, Lean terms, curve coefficients or theorem files merely to work around missing agent capabilities.
- Never invent API availability, input schemas, proof receipts or theorem status. Distinguish formalization, finite computation, a proof attempt, a certified proof and a certified refutation. Treat failed searches as unknown.

## Plugin maintenance and progressive discovery

- Discover the root facade and core responsibilities from `src/capabilities.json`, including non-responsibilities, source pointers and selected API hints. Search with the same catalog command as plugins; `--scope core` or `--scope plugin` narrows results. The index is not a promise of API semantics. Verify the actual declarations, dependency direction and acceptance tests; load details only on demand.
- Maintain the core index on package or responsibility changes. The maintenance gate checks coverage and source/document paths against the index; it cannot decide semantic equivalence or certify signatures. Do not create a separate catalog generator for core or put every API into this Skill.
- Global guidance owns framework invariants; `plugins/catalog.json` is the generated discovery index, not a second specification. Each top-level plugin owns one small `capability.json` and a README. Subpackages and nested Go modules are discovered automatically.
- Search the catalog before introducing new capability. Load the relevant plugin documentation and inspect the actual API/test contracts. A complex plugin may provide its own scoped SKILL.md; do not create one for every small package or load every plugin guide globally.
- When a plugin's capabilities, status, package/module layout or guide paths change, update its local metadata and regenerate the catalog with `python3 scripts/plugin_catalog.py --write`. Review the exact staged diff. The shared maintenance gate checks coverage, paths and catalog consistency; it does not certify API signatures, semantic equivalence or dependency policy.
- When retiring a plugin, migrate callers, remove exclusive metadata/docs/code, regenerate the catalog and record retirement in the ledger. Core remains independent of plugins.

## Mandatory temporary-code retirement

- Treat a stopgap, prototype, fallback, migration adapter or duplicated implementation as a lifecycle obligation. Read `docs/maintenance-retirements.json` on entry, and record any intentionally retained temporary path with its scope, rationale, exit condition and review trigger.
- At each related task, and before merge, reassess the open obligations against actual acceptance evidence. Once the replacement satisfies the applicable contract, migrate every caller, remove the old path and its exclusive tests/configuration/docs/dependencies, and mark the retirement with evidence. Keep regression tests that protect the replacement's behavior.
- No indefinite fallback just because it still works. Do not retain obsolete code under another name or move it to a plugin to avoid removal. For an unreleased prototype, explicitly version incompatible checkpoints; preserve actual stored data.
- A released compatibility contract, deliberately independent validator, or not-yet-equivalent replacement may require retention. Explain why, identify remaining acceptance work and when to revisit it. Never remove live safety checks or claim stability from mocks alone.
- Use the staged retirement check as a mechanical guard; inspect semantics and actual references separately. Do not alter or delete ledger entries to bypass a failure. Report completed, deferred and newly recorded retirements with the final diff.

## Mandatory post-implementation capability harvest

Every feature, example and substantial refactor must include a second framework
inventory after the business implementation works, before declaring it complete.
Inspect the entire changed business path, not only newly added files. Discover
capabilities that were absent from the framework at the start or became reusable
only after implementing the real business flow.

For each candidate capability, record the existing closest contract, concrete
reuse case, ownership boundary, and disposition:

- Reuse: if the capability already exists, replace the local implementation.
- Extend: if an existing plugin or core contract is nearly sufficient, close
  the smallest demonstrated gap there and migrate the business caller.
- Extract: if a genuinely missing, stable, domain-independent capability has
  actual duplication or a concrete independent consumer/use case, put it in
  the closest plugin (core only for execution invariants), replace its original
  local implementation, and add focused tests and documentation.
- Keep local or defer: if it is domain-specific, unstable, merely a speculative
  abstraction, or extraction increases total complexity without demonstrated
  reuse, document the reason. Do not hide an unaddressed framework gap behind
  a local wrapper.

Harvesting is a completion gate, not permission to create a plugin for every
helper. An extracted capability must be used by the actual business path;
delete its superseded local mechanism and avoid compatibility wrappers for
unreleased experiments. Update the owning plugin manifest, generated catalog and relevant plugin/example
documentation so subsequent development can discover and reuse it. Verify the
new boundary and report production Go LOC, public API and duplication changes
across the repository. If a worthwhile extraction cannot safely be completed,
state the blocker and mark the harvest incomplete rather than claim convergence.

For downstream applications, use `stepharbor search QUERY` for the pinned catalog and `stepharbor harvest scan REPORT.json` after the existing audit to review local static evidence and package navigation hints. Do not treat candidates or missing matches as semantic conclusions, or publish the raw report. Use `stepharbor harvest FILE` and `stepharbor contribute check/preview FILE` to prepare a local proposal for a demonstrated gap. Follow the consumer guide. Do not submit a public issue until the user has authorized the exact reviewed title and body. For code contributions, use a separately authorized, already pushed public framework fork/branch; review its actual diff and use `contribute pr-preview` before explicit authorization of `contribute pr`. Recheck the resulting head and use `contribute status` for read-only tracking. A valid proposal or review digest is not proof of privacy, correctness or approval; do not automatically transfer source or audit artifacts. Keep the generic implementation, tests and release in the upstream owner repository.

## Choose the smallest model

- Plain typed Go functions: synchronous business rules and calculations.
- BindTask / RunTask: one durable retryable operation.
- Flow / Bind / RunFlow: typed steps, waits and branching.
- FanOut: one bounded parallel batch and collector.
- BindTree / RunTree: recursive ownership and join.
- BindSearch / RunSearch: bounded Generate / Update / Stop with joined evaluation.
- BindDAG: multiple parents, shared evidence and dynamic dependency topology.
- For iterative DAG candidate subgraphs, inspect plugins/search.IterationPlan and reuse src/search.Strategy. Do not write another plan/verify/join engine.

For independent consumer modules, reuse `stepharbor check` and the pinned consumer CI workflow for shared Go quality checks; `hooks install` is optional and preserves existing hooks. `check --staged` only verifies staged Go formatting and cannot replace actual formatting, tests or repository-owned checks. Use the consumer guide to select CGO/Race and keep business-specific checks local. The framework's own maintenance and workflow checks remain mandatory here.

## Mandatory Go formatting gate — before every commit

For a local clone, install the tracked hook once with `bash scripts/install-hooks.sh` and verify `git config --get core.hooksPath` is `.githooks`. The hook rejects unformatted or invalid staged Go files without changing the index or worktree. Do not bypass it with `--no-verify`. If a hook path is already configured, preserve it and integrate the checks explicitly. Remote GitHub API commits do not execute local hooks; use the actual formatter gate below before publishing them. CI must also pass before merging.


For every added, modified or renamed Go file, including tests, run the actual Go formatter on the final file contents using the repository-supported toolchain:

```sh
gofmt -w path/to/changed.go path/to/changed_test.go
gofmt -l path/to/changed.go path/to/changed_test.go
```

The second command must succeed with empty output. Check the exact staged contents as well; include all affected Go modules and repeat after any later edits. Never commit or push knowingly unformatted Go code. Do not hand-align fields or guess gofmt output as a substitute. CI formatting is a second line of defense, not the first formatter.

If editing through a remote API without a real formatter, use an available execution environment that can format the exact files before publishing the commit. If none is available, disclose the blocker and do not claim formatting was run or verified; do not submit newly written unformatted Go code. A precise formatting-only repair based on an actual formatter-generated diff may be applied verbatim, with CI verification still required.

## Definition of done

The mandatory capability harvest is complete (or outstanding gaps and blockers are explicitly reported). The application expresses what to compute, validate, decide and publish. The framework owns how to execute, recover, coordinate and enforce generic limits. For refactors, report net production Go LOC for the application and entire repository separately from tests/docs, public API changes, removed duplicate state and execution paths. Moving code to plugins is not itself convergence. Explain any necessary increase. Run gofmt, focused tests, go test ./... and applicable integration/restart/failure/backend checks. Report actual results and pending checks honestly.

## Operating an existing service

Only use explicitly configured local endpoints and registered capabilities. List then describe before submitting; inspect schema, limits and operation semantics. Validate a new graph before submitting it with a stable user-scoped run ID. Never send arbitrary source code, shell commands, unapproved secrets or unrelated user data. A native Lean proposition is permitted only through an explicitly registered, isolated and verified native-math capability; the trusted Lean adapter is not such a capability.

Use status and result after submission. A completed graph can contain failed, cancelled or blocked nodes; inspect individual statuses and successful values. Reconcile the same run ID after an ambiguous request; do not generate a fresh ID to bypass duplicates. Append only previously undeclared nodes with dependencies on earlier nodes. Seal an open graph once expansion is complete. Cancellation is a destructive action; obtain appropriate user authorization and explain that external effects cannot be undone.

Do not claim an operation succeeded based on an HTTP status or tool call alone; inspect the structured error and persisted state.
