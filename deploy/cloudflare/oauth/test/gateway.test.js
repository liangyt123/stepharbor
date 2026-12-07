import assert from "node:assert/strict";
import { createHash } from "node:crypto";
import { readdir } from "node:fs/promises";
import test from "node:test";
import { Miniflare } from "miniflare";

const origin = "https://research.example.com";
const upstream = "https://mcp-origin.example.com";
const scope = "mcp:operate";
const operator = "42";
const originToken = "a".repeat(64);
const verifier = "v".repeat(64);
const proof = createHash("sha256").update(verifier).digest("base64url");
const callback = "https://client.example.com/callback";

test("workerd OAuth discovery, consent, operator identity, token exchange and MCP forwarding", async () => {
  const bundle = (await readdir("dist")).find(p => p.endsWith(".js"));
  assert.ok(bundle, "production Worker bundle");
  // Use a closed local outbound service rather than fetchMock: Miniflare
  // fetchMock delegates to Node fetch, which follows redirects itself.
  const expected = [];
  const unexpected = [];
  const expect = (url, method, reply) => expected.push({ url, method, reply });
  const mf = new Miniflare({
    modules: true, scriptPath: "dist/" + bundle, compatibilityDate: "2026-07-28",
    compatibilityFlags: ["global_fetch_strictly_public"],
    kvNamespaces: ["OAUTH_KV"],
    outboundService: async request => {
      const next = expected.shift();
      if (!next || next.url !== request.url || next.method !== request.method) {
        unexpected.push(request.method + " " + new URL(request.url).origin);
        return new Response("Unexpected outbound request", { status: 500 });
      }
      return await next.reply(request);
    },
    bindings: { PUBLIC_ORIGIN: origin, MCP_UPSTREAM: upstream + "/mcp",
      GITHUB_CLIENT_ID: "test_client", GITHUB_CLIENT_SECRET: "fixture_secret",
      GITHUB_OPERATOR_ID: operator, AUTH_EPOCH: "1", MCP_ORIGIN_TOKEN: originToken },
  });
  try {
    const send = (path, init = {}) => mf.dispatchFetch(origin + path, { redirect: "manual", ...init });
    const post = (path, fields, headers = {}) => send(path, {
      method: "POST", body: new URLSearchParams(fields),
      headers: { "Content-Type": "application/x-www-form-urlencoded", ...headers },
    });
    const rpc = { jsonrpc: "2.0", id: 1, method: "tools/list" };
    const requestMCP = (token, path = "/mcp", extra = {}) => send(path, {
      method: "POST", body: JSON.stringify(rpc),
      headers: { Accept: "application/json, text/event-stream", "Content-Type": "application/json",
        ...(token ? { Authorization: "Bearer " + token } : {}), ...extra },
    });
    let res = await requestMCP();
    assert.equal(res.status, 401, await res.clone().text());
    assert.match(res.headers.get("WWW-Authenticate"), /resource_metadata/);
    assert.equal((await (await send("/.well-known/oauth-protected-resource/mcp")).json()).resource, origin + "/mcp");
    const metadata = await (await send("/.well-known/oauth-authorization-server")).json();
    assert.equal(metadata.issuer, origin);
    assert.ok(metadata.code_challenge_methods_supported.includes("S256"));
    assert.equal((await requestMCP(originToken)).status, 401);
    assert.equal((await requestMCP("bad", "/mcp?bad=1")).status, 403);
    assert.equal((await requestMCP("bad", "/mcp/other")).status, 404);
    assert.equal((await requestMCP("bad", "/mcp", { Origin: "https://evil.example.com" })).status, 403);
    res = await send("/oauth/register", { method: "POST", headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ client_name: "Fixture <script>", redirect_uris: [callback],
        token_endpoint_auth_method: "none", grant_types: ["authorization_code", "refresh_token"],
        response_types: ["code"] }) });
    assert.equal(res.status, 201, await res.clone().text());
    const { client_id } = await res.json();
    const start = "/authorize?" + new URLSearchParams({ client_id, redirect_uri: callback,
      response_type: "code", scope, state: "client-state", resource: origin + "/mcp",
      code_challenge: proof, code_challenge_method: "S256" });
    const cookie = r => r.headers.getSetCookie().map(v => v.split(";")[0]).join("; ");
    async function login(id) {
      const page = await send(start);
      assert.equal(page.status, 200, await page.clone().text());
      assert.match(page.headers.get("Content-Security-Policy"), /frame-ancestors/);
      const html = await page.text();
      assert.ok(!html.includes("Fixture <script>"));
      const handle = html.match(/name="handle" value="([^"]+)"/)[1];
      const headers = { Cookie: cookie(page), Origin: origin };
      const forged = await post("/authorize", { handle, decision: "approve" }, { Origin: origin });
      assert.ok(forged.status >= 400);
      const approved = await post("/authorize", { handle, decision: "approve" }, headers);
      assert.equal(approved.status, 302, await approved.clone().text());
      const loginURL = new URL(approved.headers.get("Location"));
      assert.equal(loginURL.origin, "https://github.com");
      assert.equal(loginURL.searchParams.get("code_challenge_method"), "S256");
      const state = loginURL.searchParams.get("state");
      assert.ok(state);
      const path = "/github/callback?" + new URLSearchParams({ state, code: "fixture-code" });
      const stolen = await send(path);
      assert.ok(stolen.status >= 400);
      expect("https://github.com/login/oauth/access_token", "POST", async request => {
        const form = new URLSearchParams(await request.text());
        assert.equal(form.get("code"), "fixture-code");
        assert.equal(form.get("redirect_uri"), origin + "/github/callback");
        assert.equal(createHash("sha256").update(form.get("code_verifier")).digest("base64url"),
          loginURL.searchParams.get("code_challenge"));
        return Response.json({ access_token: "github_test_token" });
      });
      expect("https://api.github.com/user", "GET", request => {
        assert.equal(request.headers.get("authorization"), "Bearer github_test_token");
        return Response.json({ id });
      });
      const done = await send(path, { headers: { Cookie: cookie(approved) } });
      assert.equal(done.status, 302, await done.clone().text());
      return new URL(done.headers.get("Location"));
    }
    const denied = await login(99);
    assert.equal(denied.searchParams.get("error"), "access_denied");
    assert.equal(denied.searchParams.get("code"), null);
    const allowed = await login(42);
    assert.equal(allowed.origin + allowed.pathname, callback);
    assert.equal(allowed.searchParams.get("state"), "client-state");
    const code = allowed.searchParams.get("code");
    assert.ok(code);
    res = await post("/oauth/token", { grant_type: "authorization_code", client_id, redirect_uri: callback,
      code, code_verifier: verifier, resource: origin + "/mcp" });
    assert.equal(res.status, 200, await res.clone().text());
    const token = await res.json();
    assert.ok(token.access_token);
    assert.ok(!JSON.stringify(token).includes(originToken));
    expect(upstream + "/mcp", "POST", async request => {
      assert.equal(request.headers.get("authorization"), "Bearer " + originToken);
      assert.equal(request.headers.get("cookie"), null);
      assert.deepEqual(await request.json(), rpc);
      return Response.json({ jsonrpc: "2.0", id: 1, result: { tools: [{ name: "list_workflows" }] } });
    });
    res = await requestMCP(token.access_token, "/mcp", { Cookie: "private=fixture" });
    assert.equal(res.status, 200, await res.clone().text());
    assert.equal((await res.json()).result.tools[0].name, "list_workflows");
    // A redirect must reach the gateway without being followed by the fixture.
    expect(upstream + "/mcp", "POST", request => {
      assert.equal(request.headers.get("authorization"), "Bearer " + originToken);
      return new Response(null, { status: 302, headers: { Location: "https://evil.example.com/" } });
    });
    res = await requestMCP(token.access_token);
    assert.equal(res.status, 502, await res.clone().text());
    assert.equal(res.headers.get("Location"), null);
    assert.ok(token.refresh_token, "refresh grant");
    res = await post("/oauth/token", { grant_type: "refresh_token", client_id,
      refresh_token: token.refresh_token, resource: origin + "/mcp" });
    assert.equal(res.status, 200, await res.clone().text());
    assert.ok((await res.json()).access_token);
    res = await post("/oauth/token", { grant_type: "authorization_code", client_id, redirect_uri: callback,
      code, code_verifier: verifier, resource: origin + "/mcp" });
    assert.ok(res.status >= 400, "authorization code cannot be reused");
    assert.deepEqual(expected, []);
    assert.deepEqual(unexpected, []);
  } finally { await mf.dispose(); }
});
