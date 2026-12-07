# Optional DeepSeek integration

Target: upstream [dsh-v0.2.3-alpha.4](https://github.com/deepseek-ai/deepseek-harness/releases/tag/dsh-v0.2.3-alpha.4), an explicitly selected prerelease.
This is a narrow integration probe, not general compatibility with every
DeepSeek plugin. The official MCP client probe passed CI at e8bda016; the native workspace adapter below requires new exact-head acceptance.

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

## Call an upstream native plugin from Go

The optional Workspace adapter implements harness.Tool using a one-shot
local Node subprocess and the actual upstream
@deepseek-ai/dsh-tool-workspace-dependencies plugin. It configures only
the absolute source path and never sets the installation root. The
upstream plugin validates runtime metadata in place and does not execute
the interpreter or copy the payload.

Prepare a trusted Node 24 host in a separate directory, then install
its optional dependencies explicitly:

```sh
mkdir -p /absolute/path/to/deepseek-host
cp plugins/harness/deepseek/{package.json,guarded.mjs,workspace-host.mjs} /absolute/path/to/deepseek-host/
(cd /absolute/path/to/deepseek-host && npm install --ignore-scripts)
```

Use the actual operator-prepared DeepSeek primary-runtime directory.
Keep it immutable for the workflow version. The application configures
the absolute Node executable, trusted host and payload paths, not the model.

```go
tool, err := deepseek.NewWorkspace(nodePath, hostPath, payloadPath)
// Check err; the tool can be used in harness.Config.Tool.
// Tools: map[string]bool{deepseek.WorkspaceTool: false}
// Model action: harness.Action{Kind: deepseek.WorkspaceTool, Input: "{}"}
```

Import stepharbor/plugins/harness/deepseek. Describe(ctx) obtains the
upstream schema. Execute uses a fixed operation, a correlated call ID,
strict empty-object arguments, bounded streams and a 20-second deadline.
No ambient credentials are forwarded; no model-controlled package name,
path or command is accepted. Only trusted local code and data should be
used: this process boundary is not a sandbox.

The optional smoke test now also drives a real SQLite RunFlow through
harness.Build and this adapter, checks the upstream result, and covers
invalid arguments and pre-cancellation. The synthetic payload contains
metadata and a placeholder interpreter file; the plugin is real, but
Python execution and a complete Office runtime are not tested.

## Not yet implemented

This is one experimental, read-only native tool integration, not a
generic plugin exporter or an arbitrary DeepSeek host. No external
effect ledger, shared Agent/Session, sandbox, streaming or automatic
plugin installation is implemented. Repeated metadata queries are safe
only for the configured immutable payload; the call ID is not a durable
receipt. Stateful plugins need a separately verified execution and
reconciliation contract. Cancellation bounds the local process but
cannot establish that arbitrary external effects have stopped.

Upstream contracts:
[Tool runtime](https://github.com/deepseek-ai/deepseek-harness/blob/dsh-v0.2.3-alpha.4/packages/core/tools/README.md),
[MCP client](https://github.com/deepseek-ai/deepseek-harness/blob/dsh-v0.2.3-alpha.4/packages/mcp/mcp-client/README.md).
