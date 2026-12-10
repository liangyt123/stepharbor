# Development reference — reuse before writing

This reference serves framework maintenance and targeted consumer escalation. For routine consumer development use the installed Skill fast path. Open only the relevant section below; README, GUIDE, ARCHITECTURE, docs/APPLICATION, docs/EXTENSIONS, package READMEs and tests are search locations, not mandatory dependencies for every task.

For independent teams, follow the framework's `docs/DEVELOPMENT-WORKSPACE.md` for pinned source checkouts, Go Workspace, native Skill discovery, separate CI and upstream contribution. Run framework scripts from the framework checkout; do not assume a copied Skill includes its referenced source tree.

## Core and plugin capability discovery

Use [core capability index](../../../../src/capabilities.json) and
[plugin catalog](../../../../plugins/catalog.json) together. The former records
core ownership, non-responsibilities, source pointers and selected API names;
the latter is generated from plugin manifests. Both are navigation aids.
For example:

```sh
python3 scripts/plugin_catalog.py --find 'HTTP JSON client'
python3 scripts/plugin_catalog.py --find '鉴权' --scope core
python3 scripts/plugin_catalog.py --find 'proof' --scope plugin
```

Inspect the returned source and use `go doc github.com/liangyt123/stepharbor/src/httpkit.JSONClient`
(or the relevant package/symbol) for real signatures. Check tests and actual
callers before introducing a replacement. Missing search hits are not proof
that a capability is absent. For API-only work read both indexes at the target
ref, then open matching source files. Update the core index in the same change
as package/ownership changes; the staged maintenance check verifies package
coverage and referenced paths without generating another copy.

| Requirement | Reuse first |
|---|---|
| Durable operation | BindTask / RunTask |
| Ordered workflow | src/workflow Flow, Transform, Do, Await; Bind / RunFlow |
| Parallel or recursive work | FanOut, src/batch; BindTree / RunTree, src/orchestration |
| Iterative search and DAG | BindSearch / RunSearch, src/search; BindDAG, src/dag |
| Ranking and similarity | src/rank, src/similarity |
| Retry, checkpoints, cancellation | root handles, src/queue, src/workflow, src/recovery |
| Resource admission and budgets | src/scheduler, src/resource, src/operation, src/middleware, src/budget |
| HTTP infrastructure | src/httpkit |
| Registered capability protocol and operator client | src/service, src/service/wire, cmd/stepharbor |
| Lifecycle and observation | App.Use, src/lifecycle, plugins/observability/pprof, plugins/observability/prometheus, src/tracing |

## Plugin discovery and maintenance

Use the versioned [plugin catalog](../../../../plugins/catalog.json), not a hand-maintained plugin/API table. In a checkout:

```sh
python3 scripts/plugin_catalog.py --find 'proof'
python3 scripts/plugin_catalog.py --write
python3 scripts/plugin_catalog.py --check
```

Search matches capability tags, keywords, name, description, package paths and selected API hints. Use `--scope plugin` for plugin-only results. For API-only development fetch both indexes at the exact target ref. Open selected plugin README/SKILL files and verify signatures, tests, dependencies and actual call sites. A catalog entry is a search hint, never proof that a specific operation exists or works.

Each top-level directory under plugins owns one capability.json with description, status (active/experimental/deprecated), capabilities and keywords, plus README.md. Nested packages/modules and README/SKILL paths are indexed from repository paths, not copied manually. Keep detailed API contracts in the owning package, not global guidance. The generator reads nonignored worktree files, writes only the catalog and does not stage anything. The shared maintenance check rebuilds the expected catalog from the Git index and rejects missing manifests/docs, stale entries and mismatches. Semantic/API drift and duplicate capabilities still require review; existing Go build and core/plugin boundary checks remain authoritative.


## Boundaries

Application owns domain types and rules; plugins own optional reusable algorithms and integration adapters; core owns generic execution and consistency. Prefer existing callback shapes. Do not mirror state or add a wrapper for a single existing call. Use one worker/storage consistency domain. Preserve atomic domain writes where supported and independent external-effect idempotency.

For a long-lived app: Open, bind, Start, submit/observe, Close. Use existing Run helpers for one-shot execution. Do not create another lifecycle owner.

## Responsibility and dependency review

Use the responsibility-first gate in the Skill before changing module boundaries.
A valid decision identifies purpose, non-purpose, authoritative owner, consumers,
dependencies, semantic equivalence and acceptance evidence. Prefer retaining a
cohesive existing boundary over a speculative move. Report LOC only as a
diagnostic; it is never an architecture acceptance criterion.

| Boundary | Owns | Does not own |
|---|---|---|
| src/httpkit | Reusable HTTP server/client, JSON, authentication adapters, callback transport and HTTP lifecycle integration | Registered capability protocol, agent decisions, graph scheduling |
| src/service | Explicit capability registration, typed-handle admission, operator protocol and remote run reconciliation | HTTP server lifecycle, queue/worker scheduling, authoritative DAG persistence |
| src/service/wire | Shared operator request/response contract and bounded client usable independently of the runtime | Registry, graph execution, scheduler, application policy |
| src/dag | Graph topology, durable admission, dependency and terminal-state invariants | HTTP, operator protocol, agent tool policy |
| plugins/harness | Agent turn/tool policy and evidence presentation using existing durable execution and service contracts | Another worker, queue, DAG scheduler or authoritative graph state |

These are separate responsibilities, not a mandate to move files. In particular,
inspect httpkit's JSONClient, DecodeJSON and Authenticator before proposing
transport reuse. Their HTTP status handling, request authentication,
decoder behavior, redirect/proxy policy and dependencies may differ from the
operator wire contract. Reuse only a semantically equivalent primitive that
preserves the standalone client and safety guarantees; do not introduce a
runtime dependency into wire or service dependencies into httpkit or DAG.
Remote status observation/reconciliation does not itself drive graph scheduling.
Separate removal of obsolete compatibility APIs from removal of module boundaries.

The staged maintenance gate checks narrow, documented reverse dependencies in
formatted production Go source: httpkit must not import service, DAG or the root
facade; DAG must not import HTTP/service or the root facade; wire must not
import any StepHarbor package. Existing build/CI checks remain authoritative
for compilation, cycles and the core/plugin boundary. These are lexical
guards, not proofs of architecture or a substitute for the semantic review.

## Mathematics integration

For math-discovery, read [mathematical research reference](math-research.md). A native library integration gap belongs at the existing Lean or Sage execution boundary, not in a new application-side mathematical type system. The trusted Lean runner is not an untrusted-code sandbox. Require actual isolation and proof evidence before exposing a new native input mode or retiring the typed adapter.

## DAG and search

A DAG node receives dag.Task[Q,R] with ID, GraphID, Input and ordered Parents. BindDAG(app,name,version,limits,child) returns GraphHandle. Submit/Run seal the graph; Create/Append/Seal support bounded expansion. Snapshot observes metadata; Await observes terminal results without driving scheduling. Cancel fences admitted nodes. A graph Submit with gormqueue.Write enlists domain writes in the graph admission transaction. Redis rejects SQL callbacks. SQL outbox, arbitrary edge changes and graph retention are not supported.

For candidate subgraphs inspect plugins/search.IterationPlan before creating a new orchestration abstraction. It owns the generic iteration using src/search.Strategy. Candidate data belongs in the planning result; branch nodes read their inputs from authoritative parents. Domain-specific validation and final composition remain explicit. Use native DAG directly when a template is unsuitable. Deterministic expansion reconciliation assumes stable node identities and payloads. Automatic terminal sealing is only valid for node-owned expansion, not external producers. Runtime failure is different from a valid negative result. A display fingerprint is not proof of semantic equivalence.

For architecture changes, regressions and other improvements, use the
[iteration guide](iteration.md) to choose evidence and check the result.
Use the [performance investigation reference](performance.md) when the goal
involves timing, resource use or scale.

## Parameter-first API review

Apply the Skill's parameter-first rule to each actual business path, not only the package currently being edited. For a framework-wide audit, enumerate the core and plugin capability indexes at the target commit. For each supported business responsibility, trace the documented recommended entry point, actual application callers, policy/configuration inputs, execution and state owners, lifecycle and failure boundaries, and representative tests. Compare direct reuse, a typed policy at the canonical entry point, and a separate contract. Record dispositions in the PR: reuse, extend, retire, retain with a concrete invariant, or unresolved with a blocker. Do not create a parallel inventory or a new approval system.

Prioritize data cache entry points (`BatchReader`/ `BatchPolicy`, storage tiers, refresh and admission), application execution and orchestration (root facade, engine, worker, workflow, search and DAG), and plugin composition (retrieval, matching, ranking, model and tool execution). Then examine persistence, queue, scheduler/resource control, lifecycle and remaining indexed capabilities. These are audit targets, not claims that any named contracts are redundant or already unified. A data cache may need independent resource borrowing or direct storage semantics; durable task ownership and independent verification likewise must not disappear merely to unify signatures.

For each accepted refactor, migrate a real caller, preserve cancellation, resource bounds, durability and trust semantics, reject invalid configurations before constructing backends, test the supported modes and important failure paths, and remove genuinely superseded unpublished interfaces. Compare the actual pre/post business call, required configuration, public API, production code, and hot-path allocations or throughput when affected. Update the owning guide and discovery metadata where necessary. Unverified equivalence is a reason to retain a boundary temporarily and document the remaining acceptance work, not to claim convergence. Apply the Skill's risk-driven review policy; validate each coherent refactor before broadening its scope.


## First-use API acceptance

For an affected capability, choose a real business task and follow the existing guide to an executable call. Compare the before/after caller, mandatory parameters, concepts and setup steps; for AI discovery trace the catalog to the recommended API and example, and for operational changes exercise the documented start, observe, stop or recovery path as relevant. Check imports, safe defaults, useful errors, output, cleanup and unsupported cases. Update real examples and existing guides, keeping bilingual links synchronized. Record concrete improvements or blockers in the normal PR summary; use the Skill's usability criteria without introducing a separate checklist or review round.

## Contract and data-flow review

For an externally registered capability, use the same authoritative structural
contract for typed input, discovery and model-facing schema when possible.
Inspect plugins/llm.Schema[T] before adding a generator; it currently supports
only a subset of Go JSON encodings and is not a domain validator. Core cannot
import plugins. Reuse or relocate an implementation only when dependency
direction, compatibility and actual caller tests justify it. For constraints
not representable in the structural schema, document the semantic validator
and add boundary tests. Test backend-disabled modes, unknown fields,
mutually exclusive choices and valid examples against real admission.

For service clients, distinguish transport decoding from unnecessary
JSON -> any -> JSON -> typed value conversions. Keep strict input decoding,
bounded payloads, persisted receipt integrity and replay checks. For durable
agents, verify that a changed backend identity cannot resume or reconcile
a previous run under the old contract. Include failure/restart tests.

For substantial changes, use fast compile, unit and contract checks before
real backend integration. Cache only trusted, content-addressed build
layers under the CI platform's isolated cache scopes; never replace the
real test with a cached success marker. The exact head must be checked before
merge. Avoid unrelated commits while an important integration is running.

## Autonomous review-fix loop

Use the Skill's risk-driven review policy. Ordinary low-risk edits need no independent model review. Complete a coherent change and run focused deterministic checks before requesting targeted independent findings for material risks.

Default to zero model calls. Optional planning is local and does not invoke a model. Only when a concrete remaining risk warrants it and source disclosure is authorized, explicitly select the relevant role:

```sh
# After staging the coherent change:
go run ./examples/self-ci --target review-plan --base HEAD
# Only if warranted and authorized:
go run ./examples/self-ci --target review --base HEAD --roles reliability
```

For a branch review, use the intended base commit rather than HEAD. The target reads the immutable base and staged trees, selects source ranges, verifies quoted evidence and writes role reports. Findings are hypotheses, not proof of defects. The developer owns verification, repair and retesting; without an authorized model, examine the relevant risk directly. Re-run only for material remaining risk, within the Skill's three-round ceiling. Report actual checks and unresolved risks in the PR. Do not add a repair scheduler or execute arbitrary reviewer text.

## Mandatory capability harvest after implementation

Reinspect the implemented business flow against the current capability map.
The pre-development inventory is not sufficient: real implementation may
reveal new reusable policies, adapters and execution gaps.

| Decision | Evidence required | Completion action |
|---|---|---|
| Reuse | Equivalent existing API | Replace local logic and remove duplicate path |
| Extend | Existing contract with a demonstrated gap | Minimal extension, migrate caller, test |
| Extract | Stable independent contract, duplication or concrete independent use case | Closest plugin or core invariant, actual caller adoption, delete local implementation, test and document |
| Keep/defer | Domain-specific, unstable, no concrete reuse, or unacceptable complexity/correctness cost | Record reason and any unresolved blocker |

For each opportunity, name the business code, existing closest capability,
another concrete use case or duplication site, intended boundary, and final
decision. Do not invent a second consumer just to justify a plugin. A concrete
integration boundary can be useful with one current caller; a pass-through
wrapper generally is not. Compare total production code, public APIs, state
and concepts, not merely lines moved out of the application. Update the owning manifest and plugin documentation and regenerate the
catalog when a new reusable capability is introduced.

Do not mark a feature complete merely because its tests pass: perform this
review and complete justified extractions, or explicitly report unfinished
harvest work.

## Downstream agent contribution workflow

When a consumer implements a workaround or reusable adapter, the agent must inspect the actual code, search the pinned catalog, compare the reviewed upstream revision and decide reuse, extend, extract or keep local. Use the existing audit/harvest projection when useful; a unique adapter need not appear in duplicate-function evidence. If already fixed upstream, verify the replacement and migrate rather than submitting a duplicate. Otherwise create a sanitized minimal reproduction, an agent-authored proposal and (when authorized) a small generic upstream patch with tests in a separate framework checkout. Do not copy private code or invent acceptance evidence.

Run `stepharbor help contribute` for all commands. From an independent pinned consumer, pass the agent-written proposal JSON to `stepharbor contribute prepare` on stdin (schema and framework_version may be omitted). The normalized proposal digest supplies its ID; repeated identical input reuses the same draft. Use the returned local path; `stepharbor contribute list` locates drafts without publishing them. Validate and preview using existing commands; require an explicit repository-owner kind grant (git config --local --add stepharbor.contributionAllow KIND) and authorization for the exact public content and remote diff before publishing an Issue or Draft PR. Never modify grants on the agent's own initiative. Before any public push, run contribute patch-check FRAMEWORK_DIR REVIEWED_BASE_SHA from the consumer; check the entire committed history, licensing and private logic, and authorize the exact head. The check is bounded and heuristic, not a sandbox or guarantee of privacy. An approved proposal is not permission to upload other files. The existing hook only reminds about drafts after staged formatting passes; it never runs AI or uploads evidence. Run `stepharbor hooks install` explicitly and preserve any team hook. Install the pinned consumer CI explicitly if appropriate.

Record the upstream Issue/PR reference, workaround and retirement condition in existing team maintenance notes/ledger. On subsequent tasks query the explicit remote status if useful, confirm the actual accepted version, migrate the caller after authorized upgrade, run the consumer scenario and `stepharbor check`, then archive/delete the draft after recording the outcome. Do not introduce a second required state machine or service. See the framework's consumer guide for exact commands and field semantics.

## Code retirement review and acceptance

Use `docs/maintenance-retirements.json` as the single tracked lifecycle ledger.
An entry contains `id`, `status` (temporary or retired), `scope` (repository-relative
Git glob paths), `symbols` (exact retired identifiers; empty means prohibit the
matched files themselves), `reason`, `exit_condition`, `review_trigger`, and
`evidence` (required when retired). Scope selectors narrowly enough to avoid
unrelated code. Read the ledger directly when entering a related task.

At entry and before publication, inspect related open entries and the actual
call graph, including tests, configuration, examples, docs, imports and persisted
contracts. Decide whether to retain with a concrete blocker or retire now.
Require representative behavioral acceptance, real integration when replacing
an external integration, and regression/compatibility evidence appropriate
to the risk. Migrate callers first; delete exclusively obsolete tests and
dependencies, retain meaningful regression and independent verification.
Do not delete real data or bypass required migrations. A retirement that
still has live references is unfinished. Report old/new paths, acceptance
evidence, deletion/LOC and remaining obligations. Do not keep a legacy
implementation as fallback without an explicit supported contract.

`python3 scripts/check-maintenance.py` checks the Git index, not unstaged files.
It validates ledger shape, reports temporary entries, and rejects any tracked
retired identifier or prohibited path within its scope. Both pre-commit and
CI use this exact check. It also reports staged production Go/Python deltas and changed dependency or capability files. Use the optional --base FULL_COMMIT_SHA to report cumulative changes from the PR base to the index (CI uses this for pull requests). Reports exclude Go _test.go and Python test_*/test-* files; application means examples/. Review added public APIs and data contracts from the actual diff; line counts are informational, never a correctness or merge threshold. It neither deletes files nor infers semantic
obsolescence, and cannot detect a renamed implementation: semantic review
is mandatory. Changing or removing a retirement requires explicit review
and rationale, not merely passing the mechanical check.

## Mandatory pre-commit review

Local checkout: `bash scripts/install-hooks.sh` and verify `git config --get core.hooksPath` returns `.githooks`. The staged-content hook does not replace the explicit formatter step. GitHub API commits bypass local hooks, so a real formatter must still be run on the exact proposed Go files before publishing. Do not bypass hooks or merge failing CI.


1. Identify all changed/new/renamed Go files, including tests and nested modules. Run gofmt -w on their final contents with the actual Go toolchain. Run gofmt -l and require zero output and a successful exit before committing. Format again after subsequent edits and verify staged bytes. Never rely on visual alignment or CI to format code.
2. Run focused tests, go test ./... and relevant backend/race/restart/failure tests. Check the module's supported Go version. Do not claim an unavailable test passed.
3. Complete the post-implementation capability harvest. Inspect actual diff for duplicate execution paths, state, public wrappers, compatibility branches and dependencies. Count production Go additions/deletions (excluding _test.go) at application and repository levels; count public API changes separately. Prefer deletion for convergence work.
4. Check business invariants, boundedness, context cancellation, durable recovery and external effect idempotency. Measure performance rather than asserting speedups.
5. If no real formatter is available, report that blocker before publishing new Go code. Do not fabricate a formatter result.

Inspect working examples in quickstart, automated-testing, deep-research, scientific-discovery and math-discovery. Reuse the verified framework patterns, not incidental setup or domain-specific data. Synthetic tests are not production performance or scientific evidence.
