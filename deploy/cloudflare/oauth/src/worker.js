import { OAuthProvider, AuthorizationError, CimdFetchError, OAuthError, authorizationErrorRedirect } from "@cloudflare/workers-oauth-provider";

const SCOPE = "mcp:operate";
const MCP_PATH = "/mcp";
const MAX_BODY = (1 << 20) + 4096;
const AUTH_BODY = 16 << 10;
const escape = value => String(value).replace(/[&<>"']/g, c => "&#" + c.charCodeAt(0) + ";");

function localError(status, message) {
  return new Response(message, { status, headers: {
    "Content-Type": "text/plain; charset=utf-8", "Cache-Control": "no-store",
    "X-Content-Type-Options": "nosniff", "X-Frame-Options": "DENY",
    "Referrer-Policy": "no-referrer",
  } });
}

function config(env) {
  const pub = new URL(env.PUBLIC_ORIGIN);
  const upstream = new URL(env.MCP_UPSTREAM);
  if (pub.protocol !== "https:" || pub.origin !== env.PUBLIC_ORIGIN ||
      upstream.protocol !== "https:" || upstream.username || upstream.password ||
      upstream.port || upstream.pathname !== MCP_PATH || upstream.search || upstream.hash ||
      pub.origin === upstream.origin || !/^[0-9]+$/.test(env.GITHUB_OPERATOR_ID || "") ||
      !/^[A-Za-z0-9_]+$/.test(env.GITHUB_CLIENT_ID || "") || env.GITHUB_CLIENT_ID === "REPLACE_ME" ||
      !env.GITHUB_CLIENT_SECRET || !/^[A-Za-z0-9_-]{32,512}$/.test(env.MCP_ORIGIN_TOKEN || "") ||
      env.MCP_ORIGIN_TOKEN === env.GITHUB_CLIENT_SECRET || !/^[A-Za-z0-9_-]{1,64}$/.test(env.AUTH_EPOCH || "")) {
    throw new Error("invalid gateway configuration");
  }
  return { publicOrigin: pub.origin, upstream: upstream.href, resource: pub.origin + MCP_PATH,
    callback: pub.origin + "/github/callback", operator: env.GITHUB_OPERATOR_ID };
}

async function boundedBody(request, limit) {
  if (!request.body) return new Uint8Array();
  const reader = request.body.getReader();
  const chunks = [];
  let length = 0;
  try {
    for (;;) {
      const { value, done } = await reader.read();
      if (done) break;
      length += value.byteLength;
      if (length > limit) {
        await reader.cancel();
        return null;
      }
      chunks.push(value);
    }
  } finally { reader.releaseLock(); }
  const bytes = new Uint8Array(length);
  let offset = 0;
  for (const chunk of chunks) { bytes.set(chunk, offset); offset += chunk.byteLength; }
  return bytes;
}

async function challenge(verifier) {
  const hash = new Uint8Array(await crypto.subtle.digest("SHA-256", new TextEncoder().encode(verifier)));
  return btoa(String.fromCharCode(...hash)).replace(/\+/g, "-").replace(/\//g, "_").replace(/=+$/, "");
}

function consentPage(details, handle) {
  const publisher = details.clientDomain
    ? "Verified client metadata domain: " + escape(details.clientDomain)
    : "Client registered itself; its name is not verified.";
  return `<!doctype html><html lang="en"><meta charset="utf-8"><title>StepHarbor authorization</title>
<h1>Authorize ${escape(details.clientName)}?</h1>
<p>${publisher}</p><p>Authorization will be returned to <strong>${escape(details.redirectHost)}</strong>.</p>
${details.redirectIsLoopback ? "<p>Local application: continue only if you initiated this request.</p>" : ""}
<p>Grant <strong>mcp:operate</strong>: read research results, submit and modify research graphs, and cancel runs.
All authorized clients share the same operator's data. Only approve a trusted client.</p>
<form method="post" action="/authorize"><input type="hidden" name="handle" value="${escape(handle)}">
<button name="decision" value="approve">Allow and sign in with GitHub</button>
<button name="decision" value="deny">Deny</button></form></html>`;
}

function redirect(headers, location) {
  headers.set("Location", location);
  headers.set("Cache-Control", "no-store");
  headers.set("Referrer-Policy", "no-referrer");
  return new Response(null, { status: 302, headers });
}

// A dedicated GitHub OAuth app is used only for identity. Its access token
// is never persisted, returned to the MCP client, or forwarded to StepHarbor.
async function githubIdentity(env, cfg, code, verifier) {
  const exchange = await fetch("https://github.com/login/oauth/access_token", {
    method: "POST", redirect: "error", signal: AbortSignal.timeout(10000),
    headers: { Accept: "application/json", "Content-Type": "application/x-www-form-urlencoded" },
    body: new URLSearchParams({ client_id: env.GITHUB_CLIENT_ID, client_secret: env.GITHUB_CLIENT_SECRET,
      code, redirect_uri: cfg.callback, code_verifier: verifier }),
  });
  if (!exchange.ok) throw new Error("identity exchange failed");
  const data = await exchange.json();
  if (data.error || typeof data.access_token !== "string" || !/^[A-Za-z0-9_-]{1,512}$/.test(data.access_token)) {
    throw new Error("identity exchange failed");
  }
  const identity = await fetch("https://api.github.com/user", {
    redirect: "error", signal: AbortSignal.timeout(10000),
    headers: { Authorization: "Bearer " + data.access_token, Accept: "application/vnd.github+json",
      "User-Agent": "StepHarbor-OAuth", "X-GitHub-Api-Version": "2022-11-28" },
  });
  if (!identity.ok) throw new Error("identity lookup failed");
  const user = await identity.json();
  return Number.isSafeInteger(user.id) && user.id > 0 ? String(user.id) : "";
}

function authorizeHandler(cfg) {
  return { async fetch(request, env) {
    const url = new URL(request.url);
    const oauth = env.OAUTH_PROVIDER;
    try {
      if (url.pathname === "/authorize" && request.method === "GET") {
        const auth = await oauth.parseAuthRequest(request);
        // Require S256 even for confidential clients; one explicit operator scope.
        if (!auth.codeChallenge || auth.codeChallengeMethod !== "S256" ||
            auth.scope.some(s => s !== SCOPE && s !== "offline_access")) {
          return Response.redirect(authorizationErrorRedirect(auth, "invalid_request"), 302);
        }
        const details = await oauth.describeConsent(auth);
        const consent = await oauth.beginConsent(auth);
        consent.headers.set("Content-Type", "text/html; charset=utf-8");
        consent.headers.set("Referrer-Policy", "no-referrer");
        return new Response(consentPage(details, consent.handle), { headers: consent.headers });
      }
      if (url.pathname === "/authorize" && request.method === "POST") {
        if (request.headers.get("Origin") !== cfg.publicOrigin ||
            !request.headers.get("Content-Type")?.startsWith("application/x-www-form-urlencoded")) {
          return localError(403, "Invalid authorization form origin");
        }
        const form = await request.formData();
        const handle = form.get("handle");
        if (typeof handle !== "string" || form.getAll("handle").length !== 1 ||
            form.getAll("decision").length !== 1) return localError(400, "Invalid consent form");
        if (form.get("decision") === "deny") {
          const denied = await oauth.denyConsent(request, handle);
          return new Response(null, { status: 302, headers: denied.headers });
        }
        if (form.get("decision") !== "approve") return localError(400, "Invalid consent decision");
        // No client-supplied scope, identity, or redirect is trusted on POST.
        const approved = await oauth.approveConsent(request, handle, { scope: [SCOPE] });
        const verifier = crypto.randomUUID() + crypto.randomUUID();
        const { state, headers } = await oauth.beginUpstream(approved.request, {
          data: { verifier }, headers: approved.headers,
        });
        const login = new URL("https://github.com/login/oauth/authorize");
        login.search = new URLSearchParams({ client_id: env.GITHUB_CLIENT_ID, redirect_uri: cfg.callback,
          scope: "", state, code_challenge: await challenge(verifier), code_challenge_method: "S256" }).toString();
        return redirect(headers, login.href);
      }
      if (url.pathname === "/github/callback" && request.method === "GET") {
        const { request: original, data, headers } = await oauth.finishUpstream(request);
        const code = url.searchParams.get("code");
        if (url.searchParams.has("error") || !code || code.length > 1024) {
          return redirect(headers, authorizationErrorRedirect(original, "access_denied"));
        }
        let userId;
        try { userId = await githubIdentity(env, cfg, code, data.verifier); }
        catch (error) { console.error("Fixture identity diagnostic", error.name, error.message); return localError(502, "GitHub identity verification failed; restart authorization"); }
        if (userId !== cfg.operator) {
          return redirect(headers, authorizationErrorRedirect(original, "access_denied"));
        }
        const { redirectTo } = await oauth.completeAuthorization({
          request: original, userId, metadata: {}, scope: [SCOPE],
          props: { userId, epoch: env.AUTH_EPOCH },
        });
        return redirect(headers, redirectTo);
      }
      return localError(404, "Not found");
    } catch (error) {
      if (error instanceof AuthorizationError && error.redirectTo) {
        return Response.redirect(error.redirectTo, 302);
      }
      if (error instanceof AuthorizationError || error instanceof CimdFetchError) {
        return localError(400, "Invalid or expired authorization; start again");
      }
      return localError(503, "Authorization temporarily unavailable");
    }
  } };
}

function apiHandler(cfg) {
  return { async fetch(request, env, ctx) {
    if (ctx.auth?.userId !== cfg.operator || ctx.props?.userId !== cfg.operator ||
        ctx.props?.epoch !== env.AUTH_EPOCH || !ctx.auth?.scope?.includes(SCOPE)) {
      return localError(403, "Operator authorization required");
    }
    // The OAuth token never reaches the origin. Forward only protocol headers.
    const headers = new Headers({ Authorization: "Bearer " + env.MCP_ORIGIN_TOKEN });
    for (const key of ["Accept", "Content-Type", "MCP-Protocol-Version"]) {
      const value = request.headers.get(key);
      if (value) headers.set(key, value);
    }
    try {
      const result = await fetch(cfg.upstream, {
        method: request.method, headers, body: request.body, redirect: "manual",
        signal: AbortSignal.timeout(35000),
      });
      if ((result.status >= 300 && result.status < 400) || result.status === 401 || result.status === 403) {
        await result.body?.cancel();
        return localError(502, "MCP origin rejected the gateway");
      }
      const output = new Headers({ "Cache-Control": "no-store", "X-Content-Type-Options": "nosniff" });
      for (const key of ["Content-Type", "Retry-After", "Allow", "MCP-Protocol-Version"]) {
        const value = result.headers.get(key);
        if (value) output.set(key, value);
      }
      return new Response(result.body, { status: result.status, headers: output });
    } catch { return localError(502, "MCP origin unavailable; reconcile existing run ID before retry"); }
  } };
}

export default { async fetch(request, env, ctx) {
  let cfg;
  try { cfg = config(env); }
  catch { return localError(503, "Gateway is not configured"); }
  const url = new URL(request.url);
  if (url.origin !== cfg.publicOrigin) return localError(404, "Not found");
  if (url.pathname === MCP_PATH) {
    if (url.search || request.headers.has("Origin")) return localError(403, "Invalid MCP request");
    if (!["POST", "GET", "DELETE"].includes(request.method)) return localError(405, "Unsupported method");
  } else if (url.pathname.startsWith(MCP_PATH + "/")) return localError(404, "Not found");
  if (request.method === "POST") {
    const bytes = await boundedBody(request, url.pathname === MCP_PATH ? MAX_BODY : AUTH_BODY);
    if (!bytes) return localError(413, "Request too large");
    request = new Request(request, { body: bytes });
  }
  const provider = new OAuthProvider({
    apiRoute: MCP_PATH, apiHandler: apiHandler(cfg), defaultHandler: authorizeHandler(cfg),
    authorizeEndpoint: "/authorize", tokenEndpoint: "/oauth/token",
    clientRegistrationEndpoint: "/oauth/register",
    clientIdMetadataDocumentEnabled: true,
    resourceMetadata: { resource: cfg.resource, authorization_servers: [cfg.publicOrigin],
      bearer_methods_supported: ["header"], resource_name: "StepHarbor research" },
    scopesSupported: [SCOPE, "offline_access"], requiredScopes: [SCOPE],
    accessTokenTTL: 3600, refreshTokenTTL: 7 * 86400, clientRegistrationTTL: 30 * 86400,
    tokenExchangeCallback: ({ userId, props, env }) => {
      if (userId !== env.GITHUB_OPERATOR_ID || props?.epoch !== env.AUTH_EPOCH) {
        throw new OAuthError("invalid_grant", { description: "Operator authorization changed" });
      }
    },
  });
  try { return await provider.fetch(request, env, ctx); }
  catch { return localError(503, "Authorization service temporarily unavailable"); }
} };
