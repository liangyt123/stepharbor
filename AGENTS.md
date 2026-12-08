# Repository agent instructions

## Mandatory entry gate

For every new task (including follow-ups that change scope, and delegated work), before editing or invoking a mutating repository tool:

1. Read this root AGENTS.md, [the StepHarbor skill](.agents/skills/stepharbor/SKILL.md), and the [development reference](.agents/skills/stepharbor/references/development.md). For service operations use the [operator reference](.agents/skills/stepharbor/references/operator.md).
2. Use the agent's native repository instructions and Skill discovery when available; otherwise read the required files explicitly. For GitHub API work, read them at the exact target ref before mutation. Do not assume a file was loaded merely because it exists.
3. Read the core capability index `src/capabilities.json` and `plugins/catalog.json` at the same target ref; discover both with `python3 scripts/plugin_catalog.py --find 'capability or keyword'` in a checkout, or read the two indexes via the API. Open only matching documentation, optional scoped SKILL.md, source and tests. Identify the relevant existing framework capabilities, exact target ref and constraints. Stop before mutation if required instructions cannot be obtained. Re-read on a new task or after policy changes.

For a parent workspace or downstream application, follow the same engineering principles in the StepHarbor Skill. Resolve framework paths against the actual pinned framework checkout, and maintain each repository's own instructions, checks, capability metadata and retirement obligations according to ownership. See the [multi-repository development practice](docs/DEVELOPMENT-WORKSPACE.md).

## Mandatory execution gates

StepHarbor is the foundation for business execution. Reuse existing core and plugins first. Applications express typed business intent, not another engine. Prefer reuse and deletion over new wrappers, duplicate state, public interfaces and parallel execution paths. Remove obsolete unpublished experimental paths unless compatibility is explicitly required; protect released contracts and real user data.

**Mathematical research boundary:** For math-discovery tasks, load [the mathematical research reference](.agents/skills/stepharbor/references/math-research.md). Reuse pinned Lean/Mathlib and SageMath capabilities before adding mathematical definitions or syntax in Go. Do not grow a parallel mathematical type system or treat trusted host execution as a sandbox. Record temporary adapters in the retirement ledger; require real backend verification before retirement or completion claims.

**Core capability discovery:** Keep `src/capabilities.json` current when a core package, responsibility, source pointer or API navigation hint changes. It is a compact curated index, not a duplicate API specification. Nested packages inherit the closest documented owner unless independently indexed. The shared maintenance gate checks staged package coverage and reference paths; inspect source signatures, tests and trust boundaries before reuse. Do not inject all capability details into every prompt.

**Plugin lifecycle:** each top-level plugin owns `capability.json` and `README.md`; optional scoped SKILL.md is loaded only when relevant. Never copy the plugin inventory into global guidance. Regenerate `plugins/catalog.json` with `python3 scripts/plugin_catalog.py --write` when manifests, package paths, module paths or guide paths change; review and stage the result explicitly. The existing maintenance check validates the staged catalog and retirement ledger. Review actual API/behavior changes against plugin docs; the catalog cannot detect undocumented semantic changes.

**Responsibility-first architecture:** Correctness, safety and independent ownership take precedence over API count or LOC. Apply the Skill's responsibility-first review to boundary changes: inspect actual callers, dependency direction, state/lifecycle owners and failure/recovery invariants. Mechanical checks do not prove semantic equivalence.

**Parameter-first API convergence:** Start from the existing canonical business entry point, not merely a matching internal module. Prefer direct reuse, then typed policies or minimal contract extensions. Migrate actual callers and retire superseded unpublished public entry points. Preserve independently justified safety/ownership boundaries and hot paths. See the Skill for detailed acceptance.

**User-first API design:** Usability for human developers, AI agents and operators is a primary design goal, subject to correctness and safety. Prefer one discoverable business entry point, minimal safe inputs, progressive options and executable examples. Apply the Skill's first-use acceptance to changed APIs and operational paths; improve the real caller, not just the documentation.

**Mandatory before implementation:** For a substantial feature or refactor, apply the Skill's architecture acceptance gate before the first production-code change. Inspect target and current main, reuse candidates and actual call sites; identify the final end-to-end path, contract owners, persistence/trust boundaries, necessary framework gaps, deletion scope and concrete acceptance tests. Do not build a generic mechanism in the application first merely to extract it later. Small fixes need only a proportional check. If scope or main changes materially, reassess before editing.

**Autonomous review:** Apply the Skill's risk-driven policy: deterministic checks and final diff inspection remain mandatory; independent review is optional for low-risk work and targeted for high-risk changes. Zero to three rounds, never a fixed quota. Complete coherent changes before review; use authorized Self-CI only when justified. Human review belongs at the PR stage.

**Maintain the infrastructure itself:** Keep detailed engineering rules in the Skill, procedure and examples in the development reference, discovery in the existing capability indexes, and mechanical invariants in tests/checks. Fix the closest owner when a real failure reveals a gap; avoid duplicating rules across files, creating new review layers, or repeatedly injecting policy context. See the Skill's maintenance policy.

**Mandatory after implementation:** perform the Skill's capability harvest. Recheck the completed business flow for missing but reusable framework capabilities. Reuse, extend or extract justified capabilities, migrate the real caller, remove duplicate implementations, test and document the capability for future consumers. Record why domain-specific or speculative helpers stay local; report unfinished harvest work rather than claiming convergence.

**Mandatory code lifecycle review:** before changing a capability, inspect the retirement ledger `docs/maintenance-retirements.json` and related call sites. Register temporary implementations with a concrete exit condition and review trigger. When a replacement meets the relevant acceptance criteria, migrate callers and remove superseded implementations, fallback branches, obsolete tests, flags, dependencies and documentation in the same change. Recheck outstanding entries at each related task and before merge. Retaining a released contract, migration or deliberate independent verifier requires a documented reason and review trigger; never delete user data or remove validation to reduce LOC. Run `python3 scripts/check-maintenance.py` against the staged tree before publication (CI runs the same check). The hook checks declared retirements, not semantic equivalence. See the development reference.

**Mandatory before every Go commit:** run the actual `gofmt -w` on every changed/new/renamed Go file including tests and nested modules; run `gofmt -l` and require empty output and success on the final staged contents. Repeat after any edit. Do not guess formatting or defer it to CI. If the formatter cannot run, disclose the blocker and do not publish new unformatted Go code or claim formatting passed. Exact formatter-generated repair diffs may be applied verbatim, subject to CI verification.

Run appropriate tests and review actual diffs. For convergence report application and whole-repository production code, public API changes and removed execution/state duplication. Do not claim success without evidence.

**Local checkout setup:** run `bash scripts/install-hooks.sh` once and confirm `git config --get core.hooksPath` returns `.githooks`. The hook checks exact staged Go bytes and rejects invalid or unformatted files without restaging unrelated changes. Never bypass it with `--no-verify`. A local hook cannot intercept GitHub API commits; the mandatory actual-formatter gate above still applies there. CI is a second defense, not a substitute for pre-commit formatting.

**Workflow edits:** the existing pre-commit hook checks changed staged GitHub Actions YAML with actionlint; install the pinned version documented in README. For API commits, run actionlint on the exact proposed workflow before publishing, or disclose the blocker. Do not rely on an invalid workflow to validate itself.

**Before merge:** inspect CI for the exact PR head and require passing mandatory checks; never treat a stale successful run as verification of new code. Report formatter/test results, capability harvest, remaining blockers and the actual commit/PR. Do not claim that a hook or an agent instruction was executed without evidence.
