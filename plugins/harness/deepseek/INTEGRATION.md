# Optional DeepSeek integration

Target: upstream [dsh-v0.2.3-alpha.4](https://github.com/deepseek-ai/deepseek-harness/releases/tag/dsh-v0.2.3-alpha.4), an explicitly selected prerelease.
This is a narrow integration probe, not general compatibility with every
DeepSeek plugin. Its own CI must pass before claiming verified support.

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

Start the local service using [the existing installer](../../../../docs/AI-INTEGRATION.md).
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

## Not yet implemented

There is no Go-to-Node production transport, generic plugin exporter or
external-effect reconciliation in this increment. The test imports an
official DeepSeek client plugin and calls it through the native tool
pipeline; it does not prove compatibility with arbitrary native tool,
session, agent-loop, UI or middleware plugins. The reverse path will
require a concrete external tool, an explicitly configured host boundary
and proof of cancellation and effect safety. Do not interpret a timeout
or cancellation as proof that a remote task stopped.

Upstream contracts:
[Tool runtime](https://github.com/deepseek-ai/deepseek-harness/blob/dsh-v0.2.3-alpha.4/packages/core/tools/README.md),
[MCP client](https://github.com/deepseek-ai/deepseek-harness/blob/dsh-v0.2.3-alpha.4/packages/mcp/mcp-client/README.md).
