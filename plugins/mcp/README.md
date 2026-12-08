# MCP bridge

Independent Go module; build from this directory using its go.mod toolchain.
Both stdio (default) and remote Streamable HTTP use the same tool registration
and authenticated loopback StepHarbor execution service. No extra scheduler.
See the [operator reference](../../.agents/skills/stepharbor/references/operator.md).

## Remote service (single trusted operator)

Start the application service independently on 127.0.0.1:8787 using a private
STEPHARBOR_TOKEN. For math discovery prepare Lean/Mathlib and optionally Sage.
Build the adapter in this directory: `go build -o stepharbor-mcp .`.

Set these environment variables via protected service configuration (not Git,
command-line arguments or chat transcripts):

| Variable | Purpose |
|---|---|
| STEPHARBOR_URL | http://127.0.0.1:8787 (default) |
| STEPHARBOR_TOKEN | Internal operator token |
| STEPHARBOR_MCP_TRANSPORT | http (default stdio) |
| STEPHARBOR_MCP_LISTEN | 127.0.0.1:8790 (default) |
| STEPHARBOR_MCP_TOKEN | Separate high-entropy remote bearer token, e.g. generated with openssl rand -hex 32 |

Run `./stepharbor-mcp`. The HTTP listener rejects non-loopback binds. Use
a TLS reverse proxy on the same host. Example Caddy configuration (replace
the placeholder domain and configure its DNS):

```caddyfile
mcp.example.com {
    @mcp path /mcp
    handle @mcp {
        reverse_proxy 127.0.0.1:8790 {
            header_up Host {upstream_hostport}
        }
    }
    handle {
        respond 404
    }
}
```

External URL: https://mcp.example.com/mcp. Configure a Streamable HTTP client
to send Authorization: Bearer <remote-token> on every request. Do not pass
tokens in URL parameters. Do not expose port 8787 or 8790 publicly. Keep
proxy access logs free of credentials and request bodies; apply edge rate
limits and restrict access as appropriate. The proxy must preserve Authorization
and rewrite Host to the literal loopback upstream. Requests carrying Origin
are rejected; this endpoint is intended for server-to-server clients, not
browser JavaScript. TLS terminates at the proxy. Token rotation requires
restarting the bridge. No OAuth discovery/authorization server is provided;
clients requiring OAuth need a separately configured compatible gateway.
Do not treat this as verified ChatGPT connector support.

The SDK provides stateless Streamable HTTP with JSON responses, no session
storage or unsolicited SSE. Research state and run IDs are persisted by the
backend. Requests are bounded (1 MiB plus RPC framing; 16 concurrent HTTP
requests); backend operation deadlines still apply. Disconnecting a client
does not cancel a persisted research run. Reconcile the same run ID, or
explicitly cancel with operator approval. All authorized clients share one
operator's capabilities and run namespace. This is not multi-tenant isolation.
No arbitrary source execution. Run `go test -race ./...` in this module to
exercise both transport contracts and HTTP guards.

## Cloudflare Tunnel (optional deployment)

No Cloudflare runtime plugin is required. Install the official cloudflared
client and prepare a dedicated locally-managed named tunnel and DNS record
once, using your own authorized Cloudflare account:

```sh
cloudflared tunnel login
cloudflared tunnel create stepharbor-mcp
cloudflared tunnel route dns stepharbor-mcp mcp.example.com
```

Record the returned UUID; use its private credentials JSON (not cert.pem and
not a remotely-managed tunnel token). Do not reuse a tunnel that serves other
applications. See the [official tunnel setup](https://developers.cloudflare.com/tunnel/features/locally-managed-tunnels/create-local-tunnel/).

Start the existing internal application and authenticated HTTP MCP bridge as
above, then run from the repository root:

```sh
python3 scripts/deploy-cloudflare.py --tunnel YOUR_TUNNEL_UUID --hostname mcp.example.com
```

The script needs the existing STEPHARBOR_MCP_TOKEN in its private environment
for a local protocol preflight. It checks unauthenticated rejection,
authenticated initialization and tool discovery, validates the generated
tunnel configuration and replaces itself with the cloudflared process. The
tunnel receives neither StepHarbor token. It uses a dedicated private config
under ~/.config/stepharbor/cloudflare; identical reruns reuse the file and
differing configurations are rejected rather than overwritten. Use
--prepare-only to generate and validate config without probing or running.
Use --credentials and --port for nondefault credential path and MCP port.
This script targets POSIX hosts with Python 3; it does not install cloudflared,
create DNS, start the application/bridge, or install a system service.

Only the exact /mcp path is routed; the origin Host is overridden to the
loopback listener. Other paths receive 404. No public inbound application
ports are needed. Cloudflare terminates public TLS; preserve Authorization
and disable caching for /mcp in zone rules. Verify the public endpoint with
an authorized Streamable HTTP client and the existing remote bearer token
before use. Ctrl-C stops the tunnel, not the persisted research runs. For
continuous hosting, supervise the dedicated cloudflared config and the two
existing services using your OS service manager. This does not implement
OAuth, Cloudflare Access credential exchange, or ChatGPT account eligibility.

## Optional OAuth authorization gateway

For clients requiring OAuth rather than a static bearer, see the independent
[Cloudflare Workers gateway](../../deploy/cloudflare/oauth/README.md). It
uses the existing Tunnel and bridge, with GitHub operator identity, scoped
consent and standard MCP OAuth discovery. It does not add a Go dependency or
multi-tenant authorization. Use the gateway URL, not the origin URL.


## Data-driven workflow definitions

The MCP bridge enables immutable workflow definition tools by default. The
store is local to the bridge process and defaults to
`<user-config-dir>/stepharbor/workflows`; set `STEPHARBOR_WORKFLOW_DIR` to
choose another directory. If no OS user-config directory is available (for
example, in a sanitized child process), it falls back to
`<temp-dir>/stepharbor/workflows`. That fallback may be ephemeral; configure
an explicit directory when definitions must survive process restarts. This store contains versioned JSON definitions,
not DAG checkpoints. Back up both stores independently.

Additional tools:

- `save_workflow_definition`: save a new immutable ID/version.
- `list_workflow_definitions` and `get_workflow_definition`: inspect saved data.
- `compile_workflow_definition`: preview the typed nodes for a registered DAG binding.
- `validate_workflow_definition`: validate the compiled nodes through the application service.
- `submit_workflow_definition`: validate, then submit using the pinned service binding ID.

The application must register a generic workflow DAG using
`plugins/workflow.BindDAG` and `service.RegisterGraph`. Its capability
registry contains trusted Go handlers and input validators. A definition
references only registered capability names and versions; it cannot install
packages or execute arbitrary code. Discover the generic DAG with
`list_workflows`, then inspect its `x-step-harbor-capabilities` input-schema
extension with `describe_workflow`.

Definitions are append-only. Saving an existing ID/version is rejected;
publish changes under a new version. A submit request validates the same
compiled node batch before submission and includes the registered binding ID
so a changed application cannot silently reinterpret an old run.
