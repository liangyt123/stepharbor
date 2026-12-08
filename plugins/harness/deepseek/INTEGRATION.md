# Optional DeepSeek integration

Target: upstream [dsh-v0.2.3-alpha.4](https://github.com/deepseek-ai/deepseek-harness/releases/tag/dsh-v0.2.3-alpha.4), an explicitly selected prerelease.
The official MCP client and original native workspace adapter passed CI at 8e3eba2. The generalized standalone tool profile passed the real two-plugin integration at bfabda39; it does not imply full plugin compatibility.

## Run the real compatibility test

Use Go 1.25+, CGO, Node 24, npm, Python 3 and Bash on Linux/WSL:

```sh
STEPHARBOR_EVAL_DEEPSEEK=1 bash .github/scripts/ai-smoke.sh
```

This reuses the existing isolated StepHarbor installation, service,
auth token and SDK integration checks. It installs version-pinned direct
DeepSeek dependencies into a disposable Node directory, with lifecycle
scripts disabled. Transitive dependencies are resolved by npm; this is
not a locked production distribution. No LLM API or production credentials
are used. The normal Go build does not install Node or these dependencies.

The upstream Cordis context mounts its actual native root, tool runtime
and MCP client. The compatibility probe discovers the existing service's
read-only workflow-list tool, invokes it through the actual guarded
pipeline, verifies both advertised capabilities and checks allowlist
rejection, pre-aborted calls and a real upstream guard. A syntax-compatible
mock is not used in place of the upstream runtime.

`guarded.mjs` is a narrow adapter for an already mounted native Cordis
context. It returns only explicitly allowed tool schemas and finalized
text content. It does not run raw execute callbacks, load arbitrary npm
packages from input, forward arbitrary Agent credentials or grant
permission to call run_code. It supports standalone calls only, not tools
that require an Agent/session or interactive approval. Restrict this
adapter to operator-reviewed, repeatable read-only tools until a durable
external effect protocol is implemented. The call ID correlates the
result; it is not a durable idempotency receipt.

## Use StepHarbor from an installed DeepSeek profile

Start the local service using [the existing installer](../../../docs/AI-INTEGRATION.md).
In a trusted profile's MCP configuration, add a stdio client entry pointing
to the installed wrapper, for example:

```yaml
- id: mcp-stepharbor
  name: '@deepseek-ai/dsh-mcp-client'
  config:
    serverName: stepharbor
    transport: stdio
    command: /absolute/path/to/install/stepharbor-mcp
    args: []
```

This is the client row, not a complete profile patch. Insert it into the
intended scope following the installed version's configuration rules.
The wrapper retrieves its private token. For the default service endpoint
no extra environment is needed. The client's discovered tool names use the
mcp__stepharbor__ prefix. Configure permissions separately; the example
service remains a single trusted operator environment.

## Reference upstream plugins from Go

The optional Host implements harness.Tool with a single local Node/Cordis
boundary. The application selects a trusted JSON profile, not a plugin-specific
Go adapter. The profile specifies preinstalled package references, their
configuration and an explicit list of callable tools. Each referenced package
must be declared as an exact-version direct dependency in the host's
package.json and expose matching installed package metadata. Installation
and configuration are explicit operator actions, never model actions.

Prepare a trusted Node 24 host in a separate directory:

```sh
mkdir -p /absolute/path/to/deepseek-host
cp plugins/harness/deepseek/{package.json,guarded.mjs,host.mjs,profile.example.json} /absolute/path/to/deepseek-host/
(cd /absolute/path/to/deepseek-host && npm install --ignore-scripts)
```

Edit a private copy of the [example profile](profile.example.json) to select
the actual prepared immutable primary-runtime directory. The workspace
dependency plugin must be configured with source only (no installation root).
It reads metadata in place and never executes the interpreter.

```go
tool, err := deepseek.OpenTrusted(nodePath, hostPath, profilePath)
// Check err; assign tool to harness.Config.Tool.
// Tools: map[string]bool{"load_workspace_dependencies": false}
// Model action: harness.Action{Kind: "load_workspace_dependencies", Input: "{}"}
```

Import github.com/liangyt123/stepharbor/plugins/harness/deepseek. Describe(ctx) returns the upstream
schemas of all explicitly configured tools. The Go host reads a bounded snapshot
of the profile once. The Node host mounts the configured plugins in order
and routes the selected invocation through the existing guarded pipeline.
Both boundaries validate tool names and bounded JSON object arguments;
upstream schema validation remains authoritative. The local process has a
20-second deadline, bounded streams, a correlated call ID and no implicit
credential forwarding. The outer harness owns approvals and logical turns.

The compatibility suite now uses the same Go Host for two real upstream
references (workspace-dependencies and MCP client) in one SQLite workflow,
checks both tool results and rejects invalid profiles, forbidden tools and
pre-cancelled calls. The original standalone MCP test independently checks
the upstream guard. The metadata fixture is not a full Python installation.

## Experimental isolated host (preferred for offline tools)

Build an explicitly reviewed local image containing the host, its exact
direct dependencies and immutable tool data. The checked-in
`testdata/Dockerfile` is a metadata-only integration fixture, not a production
distribution. This test verifies only the real upstream workspace plugin;
the generic isolation test is independently owned by executor:

```sh
bash plugins/harness/deepseek/run-sandbox-smoke.sh
```

Configure the profile with source paths **inside** the image, e.g. /payload.
No bind mounts or network access are available.

```go
box, err := executor.NewDocker(dockerPath, "/var/run/docker.sock",
    imageID, "/usr/local/bin/node", "/app/host.mjs")
// Check err before using box.
tool, err := deepseek.Open(box, profilePath)
```

Use the image's immutable local sha256 ID, not a tag. Open requires a
sandbox and never falls back. OpenTrusted explicitly retains the reviewed
local mode for the existing MCP test (it needs external service access).
The isolated host uses the same profile validation and guarded upstream
tool path. It is not suitable for network MCP or writable tools.
See the [executor limits and cleanup contract](../../executor/README.md).

## Supported boundary and limitations

Only operator-reviewed, repeatable read-only tool profiles are supported.
Package names and tool allowlists do not prove that a plugin is read-only:
review mounting behavior, tool semantics, all dependencies and configuration
before enabling them. Do not give untrusted users control over the host
files, profile or dependency manifest. OpenTrusted is not a sandbox. The Docker option shares the host kernel and requires a trusted daemon and image; it is not a general untrusted code execution guarantee.
Do not put secrets in the profile; explicit child configuration can still
grant access to operator resources.

The host starts and disposes a Cordis context per invocation. This trades
startup cost for a small failure domain, not maximum throughput. It is
not a shared Agent/Session, a generic full DeepSeek profile loader or a
durable external effect ledger. Tool calls may be replayed and call IDs
are not durable receipts. Mutable tools, Agent/session-dependent plugins,
streaming, arbitrary code execution and interactive approval inside an
external Agent require separate verified contracts. A cancelled local
process does not prove that descendant processes or remote effects stopped.
Transitive npm dependencies are not yet locked by a checked-in lockfile;
production use requires dependency pinning and independent review.

Upstream contracts:
[Tool runtime](https://github.com/deepseek-ai/deepseek-harness/blob/dsh-v0.2.3-alpha.4/packages/core/tools/README.md),
[MCP client](https://github.com/deepseek-ai/deepseek-harness/blob/dsh-v0.2.3-alpha.4/packages/mcp/mcp-client/README.md).

## Complete external Agent

For Agent-level integration rather than individual Tool calls, see the separate
[official SDK acceptance path](agent/INTEGRATION.md). The full Agent keeps
its own upstream Session and loop. The durable Executor adapter is not yet
implemented; the direct SDK is not itself an idempotent executor.
