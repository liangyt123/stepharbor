# Cloudflare OAuth gateway for StepHarbor

Optional deployment layer, not a Go plugin. A single Worker uses the pinned
official Workers OAuth Provider for both authorization and protected MCP.
The existing Streamable HTTP bridge and durable research engine are unchanged.
This deployment is for one trusted operator, not multiple isolated tenants.

## Provision once

1. Configure the dedicated Cloudflare Tunnel described in
   [MCP deployment guide](../../../plugins/mcp/README.md) at a separate origin
   hostname, e.g. `mcp-origin.example.com`. Keep the bridge's existing independent
   high-entropy bearer token. No incoming server ports or public database.
2. Create a dedicated GitHub OAuth App using
   [GitHub instructions](https://docs.github.com/en/apps/oauth-apps/building-oauth-apps/creating-an-oauth-app).
   Homepage is the public Worker origin (e.g. https://research.example.com);
   callback is https://research.example.com/github/callback. No repository
   scopes are requested. Do not reuse an app with broad existing permissions.
   Record the Client ID, secret and your immutable numeric GitHub user ID
   (e.g. from GitHub's authenticated /user API). Username is not authorization.
3. Use Node >=22 and a logged-in Wrangler session in this directory.
   Run `npm ci`, then `npx wrangler kv namespace create OAUTH_KV`.
   Copy wrangler.jsonc to wrangler.local.jsonc and replace placeholder KV ID,
   custom domain, PUBLIC_ORIGIN, MCP_UPSTREAM, GITHUB_CLIENT_ID and GITHUB_OPERATOR_ID.
   PUBLIC_ORIGIN must be the exact HTTPS origin; MCP_UPSTREAM must be a distinct
   HTTPS URL ending in /mcp. Use a dedicated KV namespace per deployment.
4. Deploy only after configuring the required secrets through Wrangler:

   ```sh
   npx wrangler secret put GITHUB_CLIENT_SECRET -c wrangler.local.jsonc
   npx wrangler secret put MCP_ORIGIN_TOKEN -c wrangler.local.jsonc
   npx wrangler deploy -c wrangler.local.jsonc
   ```

   MCP_ORIGIN_TOKEN is the bridge's STEPHARBOR_MCP_TOKEN, never the internal
   STEPHARBOR_TOKEN. Do not put secrets in Git, chat, config variables or URLs.
   Wrangler may need to create the Worker on the first secret command;
   follow its prompt, then deploy. No Cloudflare account changes occur in tests.

5. Use the public URL https://research.example.com/mcp with an OAuth-capable
   Streamable HTTP client. Do not connect clients to the origin URL directly.
   Check the 401 resource metadata and authorization server metadata, complete
   consent and GitHub login, then list tools before any real research run.
   ChatGPT account/workspace eligibility and real client compatibility are
   separate acceptance gates. This project does not enable developer mode.

## Security and lifecycle

The official library owns client registration (CIMD and DCR), PKCE validation,
browser-bound consent and upstream state, code exchange, token validation,
refresh, and revocation. The consent page shows the client's identity and
redirect host and explicitly grants one full operator scope, mcp:operate.
GitHub sign-in verifies only the exact configured numeric account ID.
Upstream GitHub access tokens are discarded after the identity lookup;
they are not needed for research. No GitHub credentials reach StepHarbor.
MCP authorization is checked again on every API call. The gateway replaces
the OAuth bearer with a distinct origin bearer, forwards only selected
protocol headers, never follows origin redirects, and does not forward
cookies or browser origins. There is no token passthrough or public anonymous
execution. The upstream remains bearer-protected even if its DNS is known.

Access tokens last one hour, refresh grants seven days. Increment AUTH_EPOCH
and redeploy to invalidate all previous gateway grants (including refresh).
Changing GITHUB_OPERATOR_ID also disables earlier operators. GitHub logout
or revoking the GitHub OAuth App does not automatically revoke existing
gateway grants; use the gateway's OAuth revocation or AUTH_EPOCH. Rotate the
origin token separately on the Worker and the Go bridge. Configure Cloudflare
edge rate limits for authorization, registration, token and MCP routes; disable
caching for them. Never cache authenticated responses or log credentials.
Do not put Cloudflare Access browser-login middleware in front of the MCP
endpoint unless you have separately integrated its machine authentication.
If enabling multi-user access, implement backend data isolation and tool
authorization first. Do not simply expand the operator allowlist.

## Verification

Run `npm ci && npm test`. Tests bundle the production Worker and execute it
in local workerd/Miniflare with KV and mocked GitHub/Tunnel endpoints; no
live secrets or account are required. Verify a real GitHub login, Cloudflare
Tunnel and public HTTPS with an OAuth MCP client after deployment. The
test does not establish real ChatGPT compatibility.
