# Repository agent instructions

For every development, refactoring, architecture review, example or optimization task in this repository, read and apply [the StepHarbor skill](skills/stepharbor/SKILL.md) and [development reference](skills/stepharbor/references/development.md) before editing. For service operations follow the operator reference.

StepHarbor is the foundation for business execution. Reuse existing core and plugins first. Applications express typed business intent, not another engine. Prefer reuse and deletion over new wrappers, duplicate state, public interfaces and parallel execution paths. Remove obsolete unpublished experimental paths unless compatibility is explicitly required; protect released contracts and real user data.

**Mandatory after implementation:** perform the Skill's capability harvest. Recheck the completed business flow for missing but reusable framework capabilities. Reuse, extend or extract justified capabilities, migrate the real caller, remove duplicate implementations, test and document the capability for future consumers. Record why domain-specific or speculative helpers stay local; report unfinished harvest work rather than claiming convergence.

**Mandatory before every Go commit:** run the actual `gofmt -w` on every changed/new/renamed Go file including tests and nested modules; run `gofmt -l` and require empty output and success on the final staged contents. Repeat after any edit. Do not guess formatting or defer it to CI. If the formatter cannot run, disclose the blocker and do not publish new unformatted Go code or claim formatting passed. Exact formatter-generated repair diffs may be applied verbatim, subject to CI verification.

Run appropriate tests and review actual diffs. For convergence report application and whole-repository production code, public API changes and removed execution/state duplication. Do not claim success without evidence.

**Local checkout setup:** run `bash scripts/install-hooks.sh` once and confirm `git config --get core.hooksPath` returns `.githooks`. The hook checks exact staged Go bytes and rejects invalid or unformatted files without restaging unrelated changes. Never bypass it with `--no-verify`. A local hook cannot intercept GitHub API commits; the mandatory actual-formatter gate above still applies there. CI is a second defense, not a substitute for pre-commit formatting.
