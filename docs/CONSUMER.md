# Independent application development

[简体中文](CONSUMER.zh-CN.md) · [Application API](APPLICATION.md) · [Extensions](EXTENSIONS.md)

StepHarbor is a Go library, not a mandatory service, workspace manager or
code generator. Keep business types, repositories, data, deployment and CI
under the application team's ownership.

## 1. Install and run from an empty project

Install Go 1.25+ and a C compiler for the SQLite example (on Debian/Ubuntu:
`sudo apt-get install build-essential`). Select an actual reviewed framework
version or commit containing the configuration plugin and consumer fixture.
Do not use an unverified moving branch for a release. The following shell
commands use a placeholder; substitute the real revision.

```sh
mkdir business
cd business
export GOWORK=off
go mod init example.com/business
MODULE=github.com/liangyt123/stepharbor
REVISION='<reviewed-version-or-commit>'
go get "$MODULE@$REVISION"
framework=$(go list -m -f '{{.Dir}}' "$MODULE")
cp "$framework/testdata/downstream/main.go" .
cp "$framework/testdata/downstream/main_test.go" .
cp "$framework/testdata/downstream/config.yaml" .
go mod tidy
go test -mod=readonly ./...
APP_CONFIG=config.yaml APP_WORKERS=3 go run -mod=readonly .
go list -m "$MODULE"
```

The expected output is Result: 42. The test submits a durable task and reopens
the same database to read its persisted result. Use a new APP_JOB_ID for a
different invocation; the same logical ID is not an automatic rerun. The fixture
is the same ordinary Go code used by the framework's consumer CI, not an
internal package import. Commit go.mod and go.sum; do not commit app.db or
credentials.

### Quick start without a database or C compiler

For a first business task with no durability requirement, start in an empty
Go module with the pinned memory fixture instead of the SQLite fixture:

```sh
export GOWORK=off CGO_ENABLED=0
go mod init example.com/business
MODULE=github.com/liangyt123/stepharbor
REVISION='<reviewed-version-or-commit>'
go get "$MODULE@$REVISION"
framework=$(go list -m -f '{{.Dir}}' "$MODULE")
cp "$framework/testdata/downstream-memory/main.go" .
go mod tidy
go run -mod=readonly .
```

Expected output: Result: 42, then Result: 44. Memory does not survive closing
the application or restarting the process. This fixture is exercised by the
consumer CI. To extend it, change the typed business function and its tests;
do not create a custom scheduler or read the internal worker implementation.
For a durable workload, use the SQLite or other backend example instead.

### Download a prebuilt CLI

Once a reviewed version is published, download the matching archive and
SHA256SUMS from [GitHub Releases](https://github.com/liangyt123/stepharbor/releases).
Until then, use the version-pinned go install method below. The distribution
workflow builds and tests native Linux, Windows and macOS binaries for amd64
and arm64, with CGO disabled:

| Host | Archive |
| --- | --- |
| Linux x86-64 / WSL x86-64 | stepharbor-linux-amd64.tar.gz |
| Linux ARM64 / WSL ARM64 | stepharbor-linux-arm64.tar.gz |
| Windows x86-64 | stepharbor-windows-amd64.zip |
| Windows ARM64 | stepharbor-windows-arm64.zip |
| macOS Intel | stepharbor-darwin-amd64.tar.gz |
| macOS Apple Silicon | stepharbor-darwin-arm64.tar.gz |

Verify the archive's SHA256 against the published manifest before extraction.
For example, on Linux use `sha256sum <archive>`, on macOS use
`shasum -a 256 <archive>`, and in PowerShell use
`Get-FileHash <archive> -Algorithm SHA256`. Compare the complete hash for the
exact filename. Extract the executable and LICENSE, place the executable in
a user-owned directory on PATH, and run `stepharbor version` and
`stepharbor env check --profile cli`. No Go, Python or C compiler is needed
for these basic commands. Building/auditing your Go application still needs
its Go toolchain and any actually selected backend dependencies. The prebuilt
CLI does not include the SQLite demonstration server. No system package
installation or binary replacement is performed automatically; on macOS
these are not notarized installers. Review the release source and checksum
over a trusted connection; a checksum alone is not a signature.

Maintainers: only a stable v0.x.y or v1.x.y tag on a commit in main's history
with successful exact-commit main CI and Self-CI may produce a draft Release.
All six native test/build jobs must pass. Review the draft archives, test
results and release notes before publishing. PRs build artifacts but cannot
create releases. No tag or public release is created by the PR itself.

### Development CLI

With a reviewed revision that includes these commands, install the CLI without CGO:

```sh
CGO_ENABLED=0 go install github.com/liangyt123/stepharbor/cmd/stepharbor@$REVISION
go mod download github.com/liangyt123/stepharbor
stepharbor version
stepharbor init
stepharbor doctor
stepharbor audit
```

Add the Go binary directory to PATH. `init` uses the selected module source,
creates AGENTS.md if absent, and appends only a missing StepHarbor navigation
section to an existing file. Existing team instructions and custom navigation
are preserved; repeated init is idempotent. A differing Skill is never overwritten. `audit` delegates to the existing architecture tool at
the dependency version. It requires Go and the audited project's build environment.
These development commands reject local replacements and disable GOWORK. For joint
source development use the workspace guide. The pure-Go CLI does not provide the
SQLite `serve` command; build with CGO enabled for that demonstration service.
No automatic update, CI installation or contribution submission is performed; explicit reviewed issue submission is described below.

### Release checks and upgrade preview

Stable CLI builds check the public GitHub latest Release endpoint when an
interactive user runs init, version, help, audit or check. The request has a
two-second timeout and sends no project identifiers, credentials or source.
Release metadata is cached in the operating system's user cache directory for
24 hours (one hour after an unsuccessful request). Offline diagnostics, JSON
commands, staged hooks, CI and redirected standard streams do not trigger an
automatic request. Set STEPHARBOR_NO_UPDATE=1 to disable release network
requests. Notices go to stderr and never change files or install software.

```sh
stepharbor outdated
stepharbor outdated --offline
stepharbor update --check
stepharbor update --preview --to v0.1.0
```

Replace v0.1.0 with an actual reviewed target. The check explicitly refreshes
release metadata unless offline; its JSON reports the CLI and selected
framework versions separately, the observed stable release and check status.
Unpublished source builds and Go pseudo-versions are not treated as directly
comparable to a stable tag. No-release, unavailable and unknown states are
not evidence that the installed version is current. Cached-only results
may be stale. Preview accepts an explicit stable release or exact Go pseudo-version and
resolves the target in temporary module files. It verifies the selected module
and reports actual dependency changes and available Skill differences. It can
populate the Go cache but does not change the application's module files,
Skill or CLI. API and persistence compatibility remain unverified. Review the
target and checksums first. The CLI can be upgraded independently of
the application module. Use the explicit module upgrade and exact Git-based
rollback commands below; Skill synchronization is available separately and workflow
changes remain manual. Do not overwrite business-owned instructions or roll
back durable data implicitly.

### Recover from initialization errors

Run `stepharbor init --json` for a JSON success result on stdout or a
structured error on stderr with exit code 1. Other CLI commands accept the
global prefix `stepharbor --json-errors COMMAND` to emit the same error envelope
for returned errors; this does not change subprocess output or command-specific
success output. The envelope has schema, status (failed or partial), code,
phase, file, message, action, retryable, completed and pending fields where
applicable. Unclassified errors use COMMAND_FAILED; JSON omits raw OS errors
and private paths. Run in human mode for local details.

Initialization checks existing navigation, append access (when needed),
Skill destination and module guidance before installing. A complete Skill
is staged before being installed. Existing AGENTS.md with navigation requires
no write access. AGENTS_INVALID_FILE, AGENTS_READ_FAILED, AGENTS_WRITE_DENIED,
AGENTS_CONCURRENT_CHANGE and SKILL_CONFLICT identify common preflight failures.
Correct the indicated problem and retry; do not replace business rules.
If Skill is ready but navigation fails, status is partial, completed contains
skill and pending contains agents_navigation. AGENTS_WRITE_FAILED may mean
a partial append or newly created file; inspect the Git diff and repair only
the missing navigation before retrying. Retryable is guidance, not permission
to retry blindly. Apply-time errors can leave newly created parent directories.
This is not an atomic transaction over the entire project; use exclusive
project access. No automatic truncation or deletion of AGENTS.md is attempted.

### Apply or roll back an application dependency

Review the target release first. In an independent Git-tracked Go module,
commit go.mod and go.sum before applying. Keep exclusive access to the
module during the operation.

```sh
stepharbor update --preview --to v0.2.0
stepharbor update --apply --to v0.2.0
git diff -- go.mod go.sum
stepharbor check
# Review and commit the new module files, then synchronize Skill separately.
# To restore exact module files from an older reviewed local commit:
stepharbor update --rollback --ref FULL_COMMIT_SHA
```

The version above is an example, not a published release claim. Apply resolves
the requested stable version using Go's solver and an alternate modfile. It
validates the selected dependency (without a framework replacement), runs
go mod verify, and checks that the original committed bytes are still unchanged
before replacing only go.mod and go.sum. Rollback reads the exact two files
from the reviewed commit and rejects a verification that changes those bytes.
Both operations reject pending module-file edits, including staged edits.
They may download module dependencies and use a temporary recovery directory.
The two-file replacement is not atomic; if restoration fails, retain the
reported backup directory and inspect the Git diff. This is not a compatibility
or application test; run actual business tests and review transitive changes.
To discard an uncommitted upgrade, inspect the diff and use ordinary Git
restore for the two files yourself. CLI installation, CI, Skill and durable
data are separate; no automatic binary or data rollback is attempted.


Both preview and apply accept the exact pseudo-version selected by Go, for example
`v0.0.0-20261208151628-c6ceb0260304` (an example, not a recommendation to upgrade).
Preview also accepts `main` or `latest` and resolves the reference once using
the configured Go module proxy/network policy. The JSON report contains
`requested_target`, the exact selected `target`, and `apply_command`.
Review the fixed target and execute that command; apply rejects moving refs.
Go's latest query prefers stable releases and may resolve a pseudo-version
when there is no release. Proxy metadata can be stale; neither query guarantees
the newest GitHub commit at the instant of execution. Unsupported resolved
versions (such as ordinary prerelease tags) and check timestamps are rejected.
Stable release checks remain stable-only.

```sh
stepharbor update --preview --to main
stepharbor update --preview --to latest
# After reviewing one report, execute its fixed apply_command.
``` Preview requires committed module files, just
like apply, uses the configured Go network/cache policy, and produces schema 2
JSON on stdout; solver diagnostics go to stderr. The report includes the selected
module graph changes, affected module filenames, cached Skill file changes and
whether the installed Skill matches the old or target version. Missing cached
Skill source is reported as unknown. API/persistence compatibility is explicitly
not_checked; refer to the release compatibility checks and run actual business tests.
Apply resolves again; neither command installs the CLI or synchronizes Skill.
Use --offline only for release metadata checks. Review reports locally before sharing.

### Verify the pinned Skill

Run `stepharbor check --skill` after initialization, dependency upgrades or
guidance edits. It resolves the current independent module offline, rejects
replace directives, and compares every regular file and relative filename in
the installed Skill against the cached selected module. Missing, extra,
modified or symlinked files fail; no file is overwritten. Equal trees from
different versions are valid because the guidance is byte-identical. This
does not authenticate a compromised local cache; verify the module and its
trusted checksum separately. Ordinary `stepharbor check` also checks guidance
when its directory or AGENTS.md navigation exists. Library-only consumers
without installed guidance remain supported; use `check --skill` as an
explicit mandatory CI step if your team requires guidance even when both
navigation and the directory have been removed. Staged-format hooks remain
fast and unchanged. Resolve failures with init or an explicitly reviewed sync.

### Synchronize the installed Skill

After a reviewed Go module upgrade, use the exact previously installed
module version (not a branch or floating tag). Both versions must be present
in the module cache. Download them explicitly using Go before syncing if
needed. For example, replace v0.1.0 with the actual previous version:

```sh
go mod download github.com/liangyt123/stepharbor@v0.1.0
stepharbor env setup
stepharbor sync --from v0.1.0
stepharbor sync --from v0.1.0 --apply
```

Preview is read-only. Apply replaces only the installed StepHarbor Skill
when its complete contents match the previous module exactly. Local edits,
extra files, missing files and symlinked directories are rejected; an
already-current Skill is a no-op. The replacement is staged beside the old
tree and restores it if the installation rename fails; if restoration fails,
the backup location is reported. Run with exclusive project access and keep
the changes in Git. To reverse a Skill upgrade, first restore the project's
reviewed previous Go dependency and then sync from the newer installed
version. This is not automatic dependency, binary, CI or durable-data
rollback. Sync never changes AGENTS.md or any other application rules.
Run init to append missing navigation, and review the resulting Git diff.

### Environment management

The standalone binary has no mandatory Python, Docker, database or C compiler
dependency. Use Go and Git only for the workflows that need them. From your
application module, use:

```sh
stepharbor env
stepharbor doctor
stepharbor env check --profile build
stepharbor env check --profile contribute
stepharbor env check --profile development --require python3 --require docker
stepharbor env export --profile build > environment.json
stepharbor env setup
```

`env` inventories the CLI host and optional executable availability; it works
outside a module. `doctor` and `env check` default to the development profile.
Choose `cli`, `development`, `build`, `contribute` or `serve`. Only the build
profile loads the selected Go package dependency graph to detect active CGO
files and the configured compiler. An imported SQLite driver with CGO disabled
is a warning, not evidence of runtime SQLite use. Actual compilation and backend
tests are still required. The serve profile checks whether the CLI was built with
CGO, not whether a database is healthy.

Repeated `--require TOOL` flags check only presence on PATH, not executable
versions or service readiness. Explicitly select the tools your business uses.
Inspection uses the installed local Go toolchain and cached modules, disables
workspaces and remote module lookup, and has a 15-second timeout. Required failed
or unknown checks cause `doctor` and `env check` to return nonzero. `env export`
writes a versioned JSON inventory to stdout, without raw paths or subprocess
errors; review any report before sharing. `env setup` explicitly downloads
only the pinned framework module with Go's normal proxy and checksum settings;
it may populate the module cache and go.sum. It neither upgrades dependencies
nor installs OS software. Use Go, your platform package manager, virtual
environments or pinned container images to manage any additional requirements.

## 2. Choose the right API

| Need | Use |
| --- | --- |
| One typed function | RunTask (one-shot), BindTask (service) |
| Ordered stages | workflow.Flow(recordcodec.RecordOptions{}, ...) + Bind / RunFlow |
| Multi-parent dependency graph | BindDAG |
| Repeated decisions and bounded candidates | BindSearch / RunSearch |
| Recursive spawn/join | BindTree / RunTree |
| Stateless ranking or similarity | plugins/matching, src/rank, src/similarity |

Use `preset.Memory()` for ephemeral state, `preset.SQLite(path)` for a local
durable file, and `preset.SQL` or `preset.Redis` with caller-owned connections
for external storage. The preset package is
github.com/liangyt123/stepharbor/plugins/storage/preset.
For long-running services open once, bind before Start, reuse handles for
requests, then close or shut down within a deadline. Never create a second
scheduler in the application. See the [application guide](APPLICATION.md).

For a memory-only application, do not import the combined preset. Use the native
factory and select the existing record codec explicitly:

```go
import (
    "github.com/liangyt123/stepharbor"
    "github.com/liangyt123/stepharbor/plugins/codec/record"
    "github.com/liangyt123/stepharbor/plugins/storage/memory"
)

func memoryConfig() stepharbor.Config {
    return stepharbor.Config{
        Storage: memory.Storage(),
        RecordCodec: record.RecordOptions{},
    }
}
```

Use the returned configuration with Open or RunTask/RunFlow. No database or C
compiler is needed for the memory backend. The independent
[testdata/downstream-memory](../testdata/downstream-memory/main.go) fixture
checks the CGO-disabled build and actual package dependency closure in CI.
Module download dependencies and active compile dependencies are different.
Memory state does not survive application close or process exit.

For dependency-isolated applications, use stepharbor.Config directly. Select
one factory from the following table (paths relative to plugins/storage), not
the combined application or preset package, including preset.New.

| Backend | Storage factory | Build / runtime requirement |
| --- | --- | --- |
| Memory | memory.Storage() | Process-local; no external database |
| SQLite | sqlite.Storage(path) | CGO and C compiler; owns file connection |
| SQL (PostgreSQL/MySQL) | sqljoin.Storage(gormqueue.Store{DB: db}, prefix) | Only the selected GORM dialect; caller owns connection |
| Redis | redisqueue.Storage(redisqueue.Store{Client: client, Prefix: prefix}) | Standalone Redis; caller owns client |

Import sqljoin from plugins/storage/orchestration and redisqueue from
plugins/storage/redis. The SQL factory does not choose a dialect. Use a
dedicated stable prefix and keep the borrowed connection alive until Close.
Configure Redis persistence and noeviction. Direct Redis and PostgreSQL
examples are in testdata/downstream-redis and testdata/downstream-sql;
the SQLite fixture is testdata/downstream. CI checks their actual compile
dependency closure and runs tasks with the corresponding disposable backend.

## 3. Configuration and resources

The optional [config plugin](../plugins/config/README.md) loads ordinary typed
application structs from defaults, one JSON/YAML file, env tags and domain
validation, in that order. The fixture's APP_CONFIG selects a file; APP_DATABASE
and APP_WORKERS override its values. File absence is explicit: an empty path
means no file. Validation must finish before any resource opens. Avoid logging
secret values. Each team owns its deployment credentials and domain rules.

Pass validated settings into the existing preset or stepharbor.Config.
Workers is concurrency per plan, not a process-wide limit; use shared Resources
for CPU/database/network admission. Do not deserialize runtime objects or
callbacks, or dynamically change persistence policy during active execution.

## 4. Tests and CI

Use plain unit tests for domain functions. For durable integration, use a fresh
SQLite file in t.TempDir, then exercise failure, duplicate identity, cancellation,
restart and external-effect idempotency. If production uses SQL/Redis, test
against disposable services configured like production. Do not infer
cross-process recovery from Memory. The repository's consumer job creates a
fresh module with GOWORK=off. PRs test candidate source through an explicit
temporary replace; main tests remote resolution at the exact pushed commit
with no replacement. Only the latter verifies remote distribution.

In your own CI install the pinned Go version and required compiler/services,
then run:

```sh
export GOWORK=off
test -z "$(go list -m -f '{{if .Replace}}{{.Replace.Path}}{{end}}' github.com/liangyt123/stepharbor)"
go mod verify
go test -mod=readonly -count=1 ./...
go test -mod=readonly -race ./...
go build -mod=readonly ./...
```

Review go.mod for other local replacements. Keep tests reproducible and record
the actual dependency version. A local source integration pass is not a
release acceptance test.

### Shared consumer quality checks

Use one CLI implementation locally, in the Git hook and in reusable CI.
Run from the root Go module (run checks separately for nested modules):

```sh
stepharbor check
stepharbor ci run
stepharbor check --race
stepharbor hooks install
stepharbor hooks status
stepharbor hooks uninstall
```

The full check verifies Go formatting in the module (excluding hidden,
underscore, vendor and nested-module directories), module cache integrity,
go vet and go test with GOWORK=off and readonly module mode for vet/tests.
It does not format or stage files, and retains the selected build environment.
Go may resolve dependencies and run project tests. Race requires the
appropriate CGO toolchain. The hook only checks the exact staged Go bytes;
it does not test unstaged changes or replace the framework's internal hook.
Keep the CLI and Go on PATH for Git. Existing custom hook paths and pre-commit
hooks are preserved; integrate the command manually in those cases. Uninstall
removes only the identical managed hook. Git worktrees may share hooks.

To opt in to the public workflow, review a full upstream commit SHA that
contains consumer-ci.yml and a framework dependency that contains the CLI
check command. The two pins have different purposes: the workflow reference
is explicit; the workflow installs the CLI at the application's selected
StepHarbor module version, never at latest.

```sh
stepharbor ci init --ref FULL_COMMIT_SHA
# For SQLite or race-enabled tests, explicitly select CGO:
stepharbor ci init --ref FULL_COMMIT_SHA --cgo --race
```

Choose one initialization command. It creates
.github/workflows/stepharbor-consumer.yml without overwriting existing files.
Review and commit it. If it already exists, edit its reviewed SHA and options
yourself. The reusable GitHub Actions job currently supports a root Go module
on Linux, defaults to CGO disabled, grants read-only contents permission,
rejects framework replacements, and runs the same check command. It does not
provision service containers or replace team-specific CI. Add those jobs in the
business repository. The framework's independent consumer fixtures exercise
the candidate CLI locally in CI; actual remote reusable-workflow adoption
must also be verified after publication.


## 5. Deployment

For the SQLite consumer above, an illustrative Linux container build (not a
claim of a tested image):

```dockerfile
FROM golang:1.25-bookworm AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=1 go build -mod=readonly -o /out/business .

FROM debian:bookworm-slim
RUN mkdir /data && chown 10001:10001 /data
COPY --from=build /out/business /usr/local/bin/business
USER 10001:10001
WORKDIR /data
ENTRYPOINT ["/usr/local/bin/business"]
```

```sh
docker build -t business:dev .
docker run --rm -v business-data:/data \
  -e APP_DATABASE=/data/app.db -e APP_WORKERS=4 \
  -e APP_JOB_ID=container-first business:dev
```

Use a writable persistent volume for SQLite, not the container layer. Pin
base images by digest in production; ensure the runtime image includes the
libraries/certificates your application needs. For long-lived services, handle
SIGTERM, stop ingress, keep required dependencies running during drain, and
use App.Shutdown with a deadline. Store credentials outside images. For
external effects use stable idempotency keys and reconciliation; lease fencing
does not guarantee exactly-once external work.

## 6. AI-assisted and multi-team development

Use the installed Skill's consumer fast path for routine business work. Resolve the selected module once, read the relevant public guide/example, use `go doc` for missing signatures and compile/test the caller. Framework source, full catalog inventories and maintainer review are reserved for real gaps or material risks. Older generated AGENTS.md navigation is interpreted by task scope. After synchronizing, review the old generated sentence `Read its AGENTS.md, Skill, capability indexes and relevant source/tests before editing.` If present, replace only that obsolete framework-generated sentence with `For routine application development, follow the installed StepHarbor Skill consumer fast path; inspect framework internals only when task scope or concrete risk requires it.` Preserve team-owned instructions. Init and sync never rewrite existing navigation. Sync the Skill explicitly after an authorized dependency upgrade.

Keep business AGENTS.md with domain constraints and point it at the framework's
[Skill](../.agents/skills/stepharbor/SKILL.md) at the exact pinned revision.
Use a version-matched source checkout for capability navigation; install the
Skill through the agent's supported mechanism. No MCP server is needed merely
to read development guidance. Use [workspace practices](DEVELOPMENT-WORKSPACE.md)
only when developing framework and business together. The framework catalog is
a discovery aid, not a substitute for source signatures and tests.

## 7. Upgrade and troubleshoot

Review the target revision and its API/behavior changes, then run
`GOWORK=off go get github.com/liangyt123/stepharbor@<reviewed-version-or-commit>`,
`go mod tidy`, and your integration/race tests. Review go.mod/go.sum and pin the
result. Keep backups of durable data; test recovery and compatibility before
changing workflow versions or storage layouts. Do not roll back binaries
against incompatible persisted data without an explicit recovery plan.

| Symptom | Check |
| --- | --- |
| Cannot resolve module | Exact commit/tag, canonical module path, proxy/network, Go version |
| Undefined API | Read go doc and guides for the pinned revision, not moving main |
| SQLite build fails | CGO_ENABLED=1 and C compiler/toolchain |
| Config error | File extension, size, unknown fields, env types, validation stage; never log raw secrets |
| Duplicate task ID | Observe the original identity; new business execution uses a new ID |
| Task does not finish | Bind before Start, bound context, storage/worker errors, shared permits, durable status |
| Restart loses state | Confirm durable backend and stable version, prefix and task identity |

## 8. External acceptance and feedback

A consumer release is accepted only after remote dependency resolution,
the independent fixture, recovery tests, framework CI and review of the actual
version. A real downstream application is a separate engineering milestone.
Measure onboarding effort and business-only code; report generic gaps with a
minimal reproduction and contribute changes upstream in separate PRs. Do not
copy framework internals into business code or transfer private business data.

### Agent-driven downstream contribution

Use the same CLI from a downstream Coding Agent; no model provider or background
agent is installed by StepHarbor. On first use, run `stepharbor init`,
`stepharbor doctor`, `stepharbor hooks install` and, if the team uses GitHub
Actions, `stepharbor ci init --ref FULL_COMMIT_SHA` with a reviewed upstream
commit. Review and commit the generated guidance and CI configuration. The
hook installation remains local and explicit; do not overwrite custom hooks.

After each meaningful implementation, the agent inspects the changed business
code and checks both the pinned framework and a reviewed upstream revision.
Use `stepharbor search "docker executor"` and, when useful, the existing audit
and harvest scan. Static candidates are hints, not semantic proof; a single
new adapter may be a real contribution even without a duplicate-body hit.

If a downstream adapter already solves a generic gap, the agent creates a
minimal synthetic reproduction, compares the existing framework API and
invariants, and prepares the upstream change in a separate framework checkout.
If upstream already contains the fix, migrate the consumer instead of opening a
duplicate issue. For example, an older pin may lack Windows Docker named-pipe
support; check the current executor before proposing a change. Preserve local
transport restrictions, isolation and cleanup, and require real Docker Desktop
acceptance before claiming runtime support.

The agent, not the developer, writes the existing proposal JSON. A prepared
proposal is a local draft, not proof of a verified defect or consent to publish:

```sh
stepharbor help contribute
stepharbor contribute prepare < /path/to/agent-proposal.json
stepharbor contribute list
stepharbor contribute preview PROPOSAL_PATH
```

The input uses the existing proposal fields (kind, title, closest_contract,
gap, reuse_case, ownership, disposition, reproduction, acceptance); schema
and framework_version may be omitted. The CLI resolves the pinned module,
rejects a conflicting supplied version, validates and saves the proposal
exclusively under the current worktree Git metadata directory
`stepharbor/contributions/proposal-ID.json`. The ID is the normalized proposal digest; identical inputs reuse the draft.
It returns JSON containing the absolute path and framework version. Use that path with existing check,
preview, issue, pr-preview and pr commands. `contribute list` returns local
paths as JSON, not remote status. Files are not tracked or automatically
uploaded. On Windows PowerShell use an agent-written UTF-8 file and pipe its
content to stdin (configure UTF-8 native command encoding as needed).
Do not store secrets in proposals; keep local reports and evidence separate.
A draft cannot be overwritten by prepare; submit revised content to generate a
new content ID, or deliberately edit a draft and regenerate its preview digest.

The installed pre-commit hook still runs `check --staged`. After successful
format checking, a generic stderr reminder appears if local proposals exist.
It does not run an audit, a model, a network request or publish any content.
Custom hooks can continue to call the same command. The normal consumer CI
remains the deterministic build/test gate; semantic discovery happens in the
external agent, not on every commit.

Before any public contribution, the repository owner must explicitly grant
the allowed proposal kind in the downstream Git repository (default: none).
For example, allow only framework bug reports:

```sh
git config --local --add stepharbor.contributionAllow bug
git config --local --add stepharbor.contributionDeny private.example.test
```

Other supported kinds are capability, rule and documentation. These are local
operator settings, not agent-written permissions; the agent must not grant
itself permission or change deny markers. Remove all grants with
`git config --local --unset-all stepharbor.contributionAllow`.
The CLI checks grants and possible credentials or configured literal private
markers before Issue or Draft PR submission. Explicit authorization for the
exact reviewed content is still required. It never prints matched secrets.

Before pushing any public code, from the consumer worktree run:

```sh
stepharbor contribute patch-check /path/to/separate/stepharbor REVIEWED_BASE_SHA
```

This checks a clean, separate framework worktree's bounded linear committed
history (including intermediate patches, commit messages and author identities)
against common credential patterns and configured deny markers. It rejects
unsupported binary, symlink, submodule or merge changes. Verify the base is
the trusted public upstream commit and review all commits, licensing, source
provenance, private identifiers, business logic and synthetic tests before
authorizing a push of that exact head. A public push already discloses code;
a later PR review is too late to prevent that disclosure. The local check is
not proof of semantic privacy and does not enforce other Git/gh clients,
restrict the agent's OS permissions, or automatically verify remote patch
history. Organizations needing enforceable isolation must restrict credentials,
network egress and write access separately. No original private source, report,
customer data or confidential algorithm may be copied to a public contribution.

When authorized, the agent submits the reviewed Issue or draft PR with the
existing commands below. It records the upstream reference and the workaround
retirement condition in the team's existing maintenance notes/retirement ledger
(not a second mandatory tracker). On later sessions use
`contribute status issue NUMBER` or `contribute status pr NUMBER`, verify the
actual released/pinned fix, update the dependency and synchronize guidance,
then replace the local workaround and run the real consumer scenario plus
`stepharbor check`. Archive/remove the local draft only after recording the
outcome and verifying migration. A merged PR alone does not prove migration.
No automatic fork, push, public submission, merge, or version upgrade occurs.

### Contribute reusable capabilities and rules

After the business flow works, use the existing architecture audit locally and
review the pinned core and plugin catalogs. Apply the Skill's harvest criteria:
reuse existing capabilities first; keep domain-specific behavior local. For an
actual upstream gap, initialize one proposal per capability or rule:

```sh
stepharbor search "batch scheduling"
stepharbor audit -output architecture-report
stepharbor harvest scan architecture-report.json > harvest-local.json
stepharbor harvest proposal.json
# Fill the JSON manually or with your coding agent, using synthetic examples.
stepharbor contribute check proposal.json
stepharbor contribute preview proposal.json
# Only after authorized human review of the exact public title and body:
stepharbor contribute issue proposal.json --reviewed REVIEW_DIGEST
```

`search` and `harvest scan` read the actual downloaded capability indexes of the
project's pinned module offline. Search returns ranked keyword matches, package
names, and available API, source and documentation pointers in JSON. The scan
selects six kinds of existing static audit evidence (identical bodies, execution
overlap/repeats, component overlap, forwarding chains, and shared mechanisms).
It attaches navigation hints where a qualified framework package is referenced;
no match does not prove a capability is absent. The output includes the catalog
version, total and omitted counts, at most 200 candidates, and accepts audit
JSON up to 64 MiB. Audit and catalog revisions must be checked by the developer.
**Keep the scan output local**: it retains raw evidence including private
identifiers and paths. Candidates are not proof of redundancy, extraction
suitability, or runtime behavior. Review source, contracts and actual tests
before preparing a separate sanitized proposal.

`harvest FILE` is an alias of `contribute init`; it creates a blank proposal, not an
automated architecture judgment or source export. Record the tested framework
version (for example, from doctor), closest existing contract, gap, independent
reuse case, ownership, disposition, sanitized minimal reproduction and acceptance
evidence or required tests. Proposal kinds are capability, rule, bug and
documentation; dispositions are extend, extract and fix. Keep reuse and
keep-local decisions in the application instead. The check validates the
schema and required fields, not the truth of evidence or absence of secrets.
Review every field before publication; do not include private repositories,
credentials, customer data or proprietary code.

The preview prints the public destination, title, body and review SHA256.
Submitting requires that exact digest; changed content requires a new review.
Issue submission and the explicit PR and status commands below use the network,
via the existing authenticated GitHub CLI (`gh`) with the fixed upstream destination. It sends the reviewed title and
body, not source files, audit reports, attachments or project configuration.
Use `gh auth login` yourself if needed. For a code contribution, create a
separate fork/branch of StepHarbor, implement the generic change with tests,
link the issue in its PR and migrate the original caller after a reviewed
release. The CLI does not automatically copy code, create forks or merge PRs.

### Submit and track a code contribution

After implementing and testing the generic change in a separate public
StepHarbor fork named stepharbor (or an authorized upstream feature branch),
push that branch yourself. Use the reviewed proposal and the explicit remote
owner and branch:

```sh
stepharbor env check --profile contribute --require gh
stepharbor contribute pr-preview proposal.json YOUR_ACCOUNT:feat/generic
# Review the displayed title, body, destination and actual remote code diff.
stepharbor contribute pr proposal.json YOUR_ACCOUNT:feat/generic --reviewed REVIEW_DIGEST
stepharbor contribute status issue 123
stepharbor contribute status pr 124
```

The PR preview checks that the repository is a public StepHarbor fork (or
upstream), resolves the remote head commit and hashes it with the exact
draft PR request. The submit command checks again and rejects a changed head
or changed proposal. GitHub creates the PR against a branch, so this check is
not an atomic server-side ref lock: keep the reviewed branch unchanged and
verify the resulting PR head. Review the code itself, not only its digest.
The CLI creates a draft targeting upstream main, without cloning, forking,
pushing, merging or inspecting the business worktree. Status is a read-only
JSON response for the explicitly supplied upstream issue or PR number.
Follow upstream CI and review in GitHub, and upgrade the application only
after a verified release. No automatic issue-to-PR linking or release upgrade
is performed; add any reviewed issue reference in the proposal yourself.
