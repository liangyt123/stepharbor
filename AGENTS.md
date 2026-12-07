# Repository agent instructions

## Mandatory entry gate

For every new task (including follow-ups that change scope, and delegated work), before editing or invoking a mutating repository tool:

1. Read this root AGENTS.md, [the StepHarbor skill](skills/stepharbor/SKILL.md), and the [development reference](skills/stepharbor/references/development.md). For service operations use the [operator reference](skills/stepharbor/references/operator.md).
2. In a checkout, run `python3 scripts/agent-context.py` if the session has not received the current repository guidance. The tracked Codex hooks inject the same files at session start, prompt submission and subagent start when trusted and enabled. Do not assume an agent has read files merely because they exist. When using GitHub API tools without a checkout, fetch these exact files at the target ref before writing.
3. Read `plugins/catalog.json` at the same target ref; discover relevant plugins with `python3 scripts/plugin_catalog.py --find 'capability or keyword'` in a checkout, or read the catalog via the API. Open only matching plugin READMEs, optional SKILL.md, source and tests. Identify the relevant existing framework capabilities, exact target ref and constraints. Stop before mutation if required instructions cannot be obtained. Re-read on a new task or after policy changes. A context fingerprint is not a proof of compliance.

## Mandatory execution gates

StepHarbor is the foundation for business execution. Reuse existing core and plugins first. Applications express typed business intent, not another engine. Prefer reuse and deletion over new wrappers, duplicate state, public interfaces and parallel execution paths. Remove obsolete unpublished experimental paths unless compatibility is explicitly required; protect released contracts and real user data.

**Mathematical research boundary:** For math-discovery tasks, load [the mathematical research reference](skills/stepharbor/references/math-research.md). Reuse pinned Lean/Mathlib and SageMath capabilities before adding mathematical definitions or syntax in Go. Do not grow a parallel mathematical type system or treat trusted host execution as a sandbox. Record temporary adapters in the retirement ledger; require real backend verification before retirement or completion claims.

**Plugin lifecycle:** each top-level plugin owns `capability.json` and `README.md`; optional scoped SKILL.md is loaded only when relevant. Never copy the plugin inventory into global guidance. Regenerate `plugins/catalog.json` with `python3 scripts/plugin_catalog.py --write` when manifests, package paths, module paths or guide paths change; review and stage the result explicitly. The existing maintenance check validates the staged catalog and retirement ledger. Review actual API/behavior changes against plugin docs; the catalog cannot detect undocumented semantic changes.

**Mandatory after implementation:** perform the Skill's capability harvest. Recheck the completed business flow for missing but reusable framework capabilities. Reuse, extend or extract justified capabilities, migrate the real caller, remove duplicate implementations, test and document the capability for future consumers. Record why domain-specific or speculative helpers stay local; report unfinished harvest work rather than claiming convergence.

**Mandatory code lifecycle review:** before changing a capability, inspect the retirement ledger `docs/maintenance-retirements.json` and related call sites. Register temporary implementations with a concrete exit condition and review trigger. When a replacement meets the relevant acceptance criteria, migrate callers and remove superseded implementations, fallback branches, obsolete tests, flags, dependencies and documentation in the same change. Recheck outstanding entries at each related task and before merge. Retaining a released contract, migration or deliberate independent verifier requires a documented reason and review trigger; never delete user data or remove validation to reduce LOC. Run `python3 scripts/check-maintenance.py` against the staged tree before publication (CI runs the same check). The hook checks declared retirements, not semantic equivalence. See the development reference.

**Mandatory before every Go commit:** run the actual `gofmt -w` on every changed/new/renamed Go file including tests and nested modules; run `gofmt -l` and require empty output and success on the final staged contents. Repeat after any edit. Do not guess formatting or defer it to CI. If the formatter cannot run, disclose the blocker and do not publish new unformatted Go code or claim formatting passed. Exact formatter-generated repair diffs may be applied verbatim, subject to CI verification.

Run appropriate tests and review actual diffs. For convergence report application and whole-repository production code, public API changes and removed execution/state duplication. Do not claim success without evidence.

**Local checkout setup:** run `bash scripts/install-hooks.sh` once and confirm `git config --get core.hooksPath` returns `.githooks`. The hook checks exact staged Go bytes and rejects invalid or unformatted files without restaging unrelated changes. Never bypass it with `--no-verify`. A local hook cannot intercept GitHub API commits; the mandatory actual-formatter gate above still applies there. CI is a second defense, not a substitute for pre-commit formatting.

**Before merge:** inspect CI for the exact PR head and require passing mandatory checks; never treat a stale successful run as verification of new code. Report formatter/test results, capability harvest, remaining blockers and the actual commit/PR. Do not claim that a hook or an agent instruction was executed without evidence.
