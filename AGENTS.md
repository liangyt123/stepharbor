# Repository agent instructions

For every development, refactoring, architecture review, example or optimization task in this repository, read and apply [the StepHarbor skill](skills/stepharbor/SKILL.md) and [development reference](skills/stepharbor/references/development.md) before editing. For service operations follow the operator reference.

StepHarbor is the foundation for business execution. Reuse existing core and plugins first. Applications express typed business intent, not another engine. Prefer reuse and deletion over new wrappers, duplicate state, public interfaces and parallel execution paths. Remove obsolete unpublished experimental paths unless compatibility is explicitly required; protect released contracts and real user data.

**Mandatory before every Go commit:** run the actual `gofmt -w` on every changed/new/renamed Go file including tests and nested modules; run `gofmt -l` and require empty output and success on the final staged contents. Repeat after any edit. Do not guess formatting or defer it to CI. If the formatter cannot run, disclose the blocker and do not publish new unformatted Go code or claim formatting passed. Exact formatter-generated repair diffs may be applied verbatim, subject to CI verification.

Run appropriate tests and review actual diffs. For convergence report application and whole-repository production code, public API changes and removed execution/state duplication. Do not claim success without evidence.
