# Multi-repository development with StepHarbor

[简体中文](DEVELOPMENT-WORKSPACE.zh-CN.md)

Use one engineering method across framework and application repositories. Keep domain code, Git history, permissions, CI and release identities with their owners. No AI context injection hook or custom workspace manager is required.

For ordinary dependency use, start with the [consumer guide](CONSUMER.md); a joint workspace is not required.

## 1. Start with a pinned source checkout

The root module declares `module github.com/liangyt123/stepharbor`; both the root and MCP modules require Go 1.25 or later. For ordinary dependency use, pin a reviewed published version or commit containing the canonical module path with `go get github.com/liangyt123/stepharbor@<version-or-commit>` (replace the placeholder). Remote installation must be verified against that actual revision; no release is implied by this migration. For joint development use the source integration below.

From a directory that will contain both repositories, clone the framework and place your existing Go application next to it:

```sh
git clone https://github.com/liangyt123/stepharbor.git stepharbor
# Choose a trusted commit or tag; substitute the actual reviewed revision.
git -C stepharbor checkout --detach <framework-revision>
git -C stepharbor rev-parse HEAD
# business/ is your own checked-out Go module.
go work init ./stepharbor ./business
```

If a workspace already exists, use `go work use ./stepharbor ./business` instead. Run from the workspace parent, or explicitly select the intended GOWORK. In business/go.mod, declare `require github.com/liangyt123/stepharbor v0.0.0` if the application imports the framework. The workspace selects the checked-out module; v0.0.0 is only a local integration placeholder, not a downloadable release. Add the optional MCP module with `go work use ./stepharbor/plugins/mcp`.

## 2. Agent discovery and version alignment

In the business repository's AGENTS.md, add a short instruction; preserve existing team rules. For the sibling layout above, use:

```md
For StepHarbor-related development, read the framework at ../stepharbor,
including AGENTS.md and .agents/skills/stepharbor/SKILL.md at its pinned revision.
Apply the same engineering principles to our business code. Resolve framework
references from that checkout; read relevant capability indexes and tests.
Maintain our own business capabilities, validation and retirement obligations.
Do not change upstream or disclose private code without authorization.
```

Paths are relative to the business repository root. If working from the workspace parent, explicitly tell the agent where the two repositories are and load both sets of instructions. A submodule or monorepo can use the same navigation with its actual relative paths. Do not rely on nested instructions being discovered from an unrelated directory.

Use the chosen agent's native Skill installation when available. For example, copy the complete `.agents/skills/stepharbor` directory from the pinned framework revision into the business project's `.agents/skills/` for Codex, only if that destination is absent; retain the source checkout for catalog and API lookup. Treat the installed copy as a versioned distribution, not another policy authority. Update it explicitly with the framework revision; do not overwrite unrelated agent configuration. Do not install the runtime service merely to obtain development guidance.

From the framework root, use:

```sh
python3 scripts/plugin_catalog.py --find 'batch cache'
```

API-only agents should fetch the same files at the actual framework ref. Skill instructions guide decisions; tests, compiler constraints and repository-required checks enforce only mechanically verifiable properties.

## 3. Develop and verify together

Use a team fork and feature branch for framework changes. Keep private domain logic in the application. Reuse or extend existing framework entry points before introducing new abstractions; migrate real callers and examples, preserve invariants, and apply risk-driven review. Keep local capability indexes and retirement records proportional to actual reusable capabilities and temporary code. Maintain framework metadata only when its owner changes.

From the workspace parent:

```sh
(cd stepharbor && go test ./...)
(cd business && go test ./...)
```

For changed Go files run the actual formatter before committing. Exercise relevant integration, cancellation and recovery tests where affected. For the optional MCP module, test it separately with Go 1.25+. A workspace does not automatically run every nested module's tests.

Commit and open PRs in the owning repositories separately. Record the exact framework commit tested by the application. Use sanitized minimal reproductions and generic regression tests for upstream contributions; never publish private application data or credentials. Do not merge either dependent change until its actual integration is verified.

## 4. Reproducible CI and deployment

Each team controls its own CI and required branch checks. For source-based joint development, provision the same trusted framework commit at the expected sibling path in CI and use the same Go Workspace, or explicitly configure a local replacement. Verify both repositories at the recorded commits. A local checkout path alone is not a reproducible dependency.

For an independent build using the current source layout, add a local replacement in the application module (`go mod edit -replace=github.com/liangyt123/stepharbor=../stepharbor`) only when the deployment and CI intentionally provision that path. Then test with `GOWORK=off go test ./...` from business/. A local replacement test does not verify remote dependency resolution. For ordinary remote dependency use, pin a verified published version or commit containing the canonical module path and verify with GOWORK=off and no local replacement.

Never commit developer-specific absolute paths or silently change existing workspaces. Keep workspace files local unless the team intentionally versions a portable layout. Use branch protection for necessary checks; do not require independent model review for every edit. Reusable checks can be extracted from demonstrated common needs, not copied wholesale from the framework's internal catalog rules.

This is a documented source-integration workflow, not a new installer, release service or cross-repository orchestrator.
