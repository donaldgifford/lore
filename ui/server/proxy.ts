import type { Hono } from "hono";
import type { StatusCode } from "hono/utils/http-status";

import type { Config } from "./config";
import { Field, type Logger } from "./log";
import type { SealedCookie, Session } from "./session";
import { clientSpan, endClientSpan, traceContextOf } from "./tracing";
import { apiBase, sessionPath, type UpstreamFetch } from "./upstream";

// publicApiPaths are the operations api/openapi.yaml declares with
// `security: []` that a browser may call, proxied with or without a
// session. proxy.test.ts holds this list to the spec.
export const publicApiPaths = new Set([`${apiBase}/meta`, `${apiBase}/status`]);

// Hop-by-hop headers never cross the proxy (RFC 9110 § 7.6.1). Nor do
// Cookie (the session is the BFF's), Host and Authorization, which is
// set from the session and from nowhere else.
const dropRequest = new Set([
  "connection",
  "keep-alive",
  "proxy-authenticate",
  "proxy-authorization",
  "proxy-connection",
  "te",
  "trailer",
  "transfer-encoding",
  "upgrade",
  "host",
  "cookie",
  "authorization",
  "content-length",
  "origin",
]);

const dropResponse = new Set([
  "connection",
  "keep-alive",
  "proxy-authenticate",
  "proxy-connection",
  "te",
  "trailer",
  "transfer-encoding",
  "upgrade",
  "set-cookie",
  "content-encoding",
  "content-length",
]);

const safeMethods = new Set(["GET", "HEAD"]);

const problemType = "application/problem+json";

export interface ProxyDeps {
  config: Config;
  session: SealedCookie<Session>;
  log: Logger;
  fetch: UpstreamFetch;
}

// mountProxy forwards /api/* to API_UPSTREAM as the signed-in person.
// The browser's cookie becomes the API's bearer here and only here; a
// request that changes anything has to come from our own origin.
export function mountProxy(app: Hono, deps: ProxyDeps): void {
  app.all("/api/*", async (c) => {
    const method = c.req.method;
    const url = new URL(c.req.url);
    const requestId = c.req.header("x-request-id") || crypto.randomUUID();
    const problem = (status: 401 | 403 | 404 | 502, title: string, detail: string) =>
      c.body(JSON.stringify({ type: "about:blank", title, status, detail, request_id: requestId }), status, {
        "content-type": problemType,
        "x-request-id": requestId,
        "cache-control": "no-store",
      });

    // Signing in and out go through /auth, where the BFF supplies what
    // the browser must not choose.
    if (url.pathname === sessionPath || url.pathname.startsWith(`${sessionPath}/`)) {
      return problem(404, "Not Found", "there is nothing here");
    }
    // CSRF: SameSite=Lax already keeps the cookie off cross-site POSTs;
    // the exact Origin match is the second lock.
    if (!safeMethods.has(method) && c.req.header("origin") !== deps.config.publicUrl.origin) {
      return problem(403, "Forbidden", "cross-origin request refused");
    }

    const s = deps.session.read(c);
    if (!s && !publicApiPaths.has(url.pathname)) {
      return problem(401, "Unauthorized", "sign in at /auth/github/login");
    }

    // The upstream's origin plus the request's path: nothing in the
    // request chooses the host.
    const target = new URL(`${deps.config.apiUpstream.origin}${url.pathname}${url.search}`);
    const named = new Set(
      (c.req.header("connection") ?? "")
        .split(",")
        .map((h) => h.trim().toLowerCase())
        .filter(Boolean),
    );
    const headers = new Headers();
    c.req.raw.headers.forEach((v, k) => {
      if (!dropRequest.has(k) && !named.has(k)) {
        headers.set(k, v);
      }
    });
    headers.set("x-request-id", requestId);
    if (s) {
      headers.set("authorization", `Bearer ${s.sid}`);
    }

    // The API is told the BFF's own span as the parent, never a
    // traceparent from the browser as it stands.
    const span = clientSpan(traceContextOf(c.req.raw), method, "/api/*", headers);
    let upstream: Response;
    try {
      const body = safeMethods.has(method) ? undefined : await c.req.arrayBuffer();
      upstream = await deps.fetch(target, { method, headers, redirect: "manual", ...(body ? { body } : {}) });
    } catch (err) {
      endClientSpan(span, undefined);
      deps.log("error", "api upstream unreachable", { [Field.requestId]: requestId, [Field.error]: withoutTarget(String(err), target) });
      return problem(502, "Bad Gateway", "the API is unreachable");
    }
    endClientSpan(span, upstream.status);

    // The API no longer knows the session (signed out elsewhere, revoked
    // on GitHub, expired): the cookie is of no more use.
    if (upstream.status === 401 && s) {
      deps.session.clear(c);
    }
    upstream.headers.forEach((v, k) => {
      if (!dropResponse.has(k)) {
        c.header(k, v, { append: true });
      }
    });
    c.header("x-request-id", requestId);
    c.status(upstream.status as StatusCode);
    return c.newResponse(method === "HEAD" ? null : upstream.body);
  });
}

// withoutTarget is an error's text with the URL it was about taken out:
// the path can name a repository, and the query holds what was searched
// for (IMPL-0002 Phase 10).
export function withoutTarget(text: string, target: URL): string {
  let out = text.replaceAll(target.href, "<api>");
  if (target.search) out = out.replaceAll(target.search, "");
  if (target.pathname !== "/") out = out.replaceAll(target.pathname, "<path>");
  return out;
}
