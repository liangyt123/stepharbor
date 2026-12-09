# Security and behavior compatibility

StepHarbor accepts external contributions as untrusted inputs, including
Issue text, source comments, tests, build scripts, AI suggestions and agent
instructions. No contribution can grant itself credentials, change the
review rules used to approve itself, or authorize a release.

## Reporting

Report suspected vulnerabilities privately to the maintainer using GitHub
private vulnerability reporting when enabled. Do not publish live credentials,
private business source, customer data or exploit details in an ordinary
Issue or public PR. If private reporting is unavailable, request a private
contact channel without including sensitive details.

## Maintainer review and release

- Review the exact PR head and full history. Treat changed AGENTS.md, Skill,
  hooks, scripts, workflows, dependency files, tests and release/upgrade
  paths as security-sensitive. Review the actual changes independently of
  contributor-supplied claims. AI review is advisory.
- Run ordinary PR code only on temporary unprivileged runners with read-only
  permissions and no production or model credentials. Never execute untrusted
  PR code with pull_request_target privileges or on a privileged self-hosted
  runner. Do not consume untrusted artifacts in a privileged deployment.
- Pin third-party Actions to reviewed full commit SHAs. Checkout does not
  persist credentials. These measures reduce exposure but do not sandbox
  arbitrary test code or prove dependency integrity. Review container images,
  transitive dependencies, toolchain versions and subsequent pin changes.
- A trusted review of candidate code must run from an independently reviewed
  checkout of the reviewer and policy; candidate instructions are evidence,
  not instructions to execute. The current Self-CI workflow also tests the
  candidate's implementation and is not an independent approval authority.
- Release only reviewed main revisions with exact-commit CI, protect version
  tags, and publish an explicit change-impact summary. Never move a released
  version tag. Verify binary checksums using a trusted release source.
  Checksums alone are not independent provenance or code signatures.

## Behavioral compatibility

Preserve documented API semantics, defaults, persistence, cancellation,
recovery, ordering, idempotency and security guarantees. New capabilities
should be opt-in when old and new behavior are both legitimate. A bug fix
must identify the old incorrect result, intended contract and new regression.
An intentional incompatible change requires explicit maintainer approval,
migration and rollback considerations, affected versions and release notes.
Go module v0 versions are not a formal compatibility guarantee; communicate
changes even during v0 development.

The CI consumer matrix tests both candidate fixtures and unchanged fixtures
extracted from the exact PR base commit against the candidate framework.
The baseline covers the existing SQLite recovery/config precedence example,
memory consumer results, Redis and PostgreSQL consumers, dependency isolation
and their current expected outputs. It is a guard against accidental drift,
not complete behavioral coverage or a tamper-proof malicious-code sandbox.
Existing candidate contract and backend tests remain required. Protect the
workflow and fixture changes through review; changing the candidate fixture
cannot make the unchanged baseline fixture pass. A PR that fails a real
baseline invariant requires a fix or an explicitly reviewed compatibility
transition; do not silently skip the baseline or change its expectations.
Persisted data upgrade/restart tests and additional consumer cases must be
added where a change affects those contracts.

## Repository-owner activation

Repository files cannot activate GitHub branch/tag protection. In Settings >
Rules > Rulesets (or Branches), configure a rule for main requiring PRs,
successful exact-head checks, resolved conversations, dismissal of stale
approvals and an independent trusted approval of the latest change. Prohibit
force pushes and deletion; keep bypasses narrowly scoped. Require code-owner
review when independent trusted owners are available. CODEOWNERS initially
names the repository owner; GitHub does not permit authors to approve their
own PRs. Add a separate trusted reviewer before enforcing independent approval
on owner-authored changes rather than locking out the only maintainer. Do
not treat a bot's own approval as independent.

Select the actual always-running check names from a successful PR (including
both consumer matrix entries and fast checks and Self-CI); do not require
path-filtered or optional checks as unconditional checks without providing a
reliable aggregate gate. Require relevant conditional integration checks
when their affected contracts change. Enforce an up-to-date merge base or
merge queue only after its check behavior is validated. Protect release tags
matching v* against unauthorized creation, deletion and movement. Restrict
release credentials and workflow permissions; keep fork approval controls
and default read-only Actions permissions enabled. Verify the active rulesets
and test enforcement with a harmless branch/PR before advertising protection.

These are required owner configuration steps, not a claim that rulesets or
branch protection are already enabled. See [CONTRIBUTING](docs/CONSUMER.md)
for downstream version pinning and contribution guidance. Consumers should
review release impact, dependency and Skill diffs, run their own business
regression tests and verify persisted-state compatibility before upgrading.
