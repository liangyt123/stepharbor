# Release compatibility and upgrade review

Before publishing a reviewed release, run the API compatibility workflow
against the previous supported release commit (manual dispatch with its full
SHA). PRs use the exact PR base. The pinned Go apidiff checker compares the
root facade and public root-module packages under src and plugins, using
type-checked exports from independent revision trees. It reports additions
and incompatible changes and fails on incompatible findings. The checker
uses Go 1.26 only in its own CI job; the library's supported toolchain remains
as declared in go.mod. Internal packages, examples, commands, nested modules
and non-default platform or build-tag APIs are outside this check. A green
result is not proof of behavioral or data compatibility.

The upgrade-impact artifact contains the raw API reports and impact.json,
a categorized changed-file inventory. Run locally from a full checkout:

    python3 scripts/upgrade_impact.py BASELINE_FULL_SHA HEAD

Review every category, including other, before release. Classifications
are intentionally conservative and are not a substitute for semantic review.
No inventory entries does not mean no risk. Include in release notes:

- Supported baseline and target versions, affected consumers and API changes.
- Default behavior, retries, cancellation, recovery, and security changes.
- Persistent format, migration, mixed-version and rollback limitations.
- Dependency, toolchain, CLI, Skill, and configuration changes.
- Required business acceptance tests and known remaining limitations.

For v0 releases, explicitly identify incompatible changes and migration
requirements. Do not weaken the gate to make a change pass. An incompatible
transition requires a separately reviewed change to the compatibility
policy and migration plan. Prefer compatible additions and opt-in behavior.
Do not claim v1 compatibility until the public contract and support policy
are stable. Never move an already released tag.

Downstream teams must retain exact go.mod/go.sum, verify the release,
run their own business and persisted-state tests, and review the impact
report before installing. The existing update preview is still a read-only
command plan; it does not yet automatically retrieve this CI artifact.
