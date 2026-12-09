## Intent and ownership

Describe the framework contract or capability affected, the independent use
case, and why the existing API cannot be reused unchanged.

## Behavior and compatibility

- Existing callers/defaults: unchanged / corrected bug / intentional behavior change
- Affected public API, persisted state, recovery, retries, cancellation, ordering,
  security guarantees, dependency or agent-guidance changes:
- Evidence (including the original consumer or regression, before/after behavior):
- Affected versions, required migration, rollback limitations, release-note text:

Use "none" with a reason if a field does not apply. Prefer explicit opt-in
policies for new behavior. Do not weaken existing tests to make a change pass.

## Security and validation

- Source provenance and licenses; no private downstream code or data:
- Dependency, permissions, network, process, filesystem and workflow changes:
- Exact-head checks, baseline consumer results, actual backend verification:
- Remaining risks or unverified scenarios:

For changes to review rules, tests, workflows, release/upgrade mechanisms,
Skill or hooks, request explicit maintainer review of those changes as well
as the implementation. CI and AI findings are evidence, not authorization.
