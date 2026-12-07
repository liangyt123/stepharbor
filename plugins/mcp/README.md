# MCP bridge

Independent Go module; build from this directory using its go.mod toolchain.
Both stdio (default) and remote Streamable HTTP use the same tool registration
and authenticated loopback StepHarbor execution service. No extra scheduler.
See the [operator reference](../../skills/stepharbor/references/operator.md).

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
