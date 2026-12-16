import { describe, expect, test } from "bun:test";
import { readFileSync } from "node:fs";

import { createApp } from "./app";
import { publicApiPaths } from "./proxy";
import { sessionCookie } from "./session";
import { fakeApi, type Call, origin, quiet, testConfig } from "./testing/env";

const sessionId = `lore_sess_${"s".repeat(43)}`;
const config = testConfig();

// cookie is a browser's sealed session, as a sign-in leaves it.
const cookie = () => {
  const sealed = sessionCookie(config.sessionKeys).seal({ uid: 7, sid: sessionId }, Math.floor(Date.now() / 1000) + 600);
  return { cookie: `__Host-lore_session=${sealed}` };
};

function setup(respond: (call: Call) => Response = () => Response.json({ login: "alice" })) {
  const api = fakeApi(respond);
  const app = createApp({ config, staticDir: "/nonexistent", log: quiet, fetch: api.fetch });
  return { api, app };
}

describe("the /api proxy", () => {
  test("a signed-in request reaches the API as the session, and as nothing else", async () => {
    const { api, app } = setup();
    const res = await app.request("/api/v1/me?x=1", {
      headers: { ...cookie(), authorization: "Bearer something-the-browser-made-up", "x-request-id": "req-1", accept: "application/json" },
    });
    expect(res.status).toBe(200);
    expect(await res.json()).toEqual({ login: "alice" });
    expect(res.headers.get("x-request-id")).toBe("req-1");

    const call = api.calls[0];
    expect(call?.url.toString()).toBe("http://lore-api.lore.svc:8080/api/v1/me?x=1");
    expect(call?.headers.get("authorization")).toBe(`Bearer ${sessionId}`);
    expect(call?.headers.get("cookie")).toBeNull();
    expect(call?.headers.get("accept")).toBe("application/json");
    expect(call?.headers.get("x-request-id")).toBe("req-1");
  });

  test("without a session the API is not asked", async () => {
    const { api, app } = setup();
    for (const headers of [{}, { cookie: "__Host-lore_session=garbage" }, { authorization: `Bearer ${sessionId}` }]) {
      const res = await app.request("/api/v1/me", { headers });
      expect(res.status).toBe(401);
      expect(res.headers.get("content-type")).toBe("application/problem+json");
    }
    expect(api.calls).toHaveLength(0);
  });

  test("a public operation is proxied without a session", async () => {
    const { api, app } = setup(() => Response.json({ version: "dev" }));
    const res = await app.request("/api/v1/meta");
    expect(res.status).toBe(200);
    expect(api.calls[0]?.headers.get("authorization")).toBeNull();
  });

  test("the session operations are not reachable from a browser", async () => {
    const { api, app } = setup();
    for (const method of ["POST", "DELETE", "GET"]) {
      const res = await app.request("/api/v1/session", { method, headers: { ...cookie(), origin } });
      expect(res.status).toBe(404);
    }
    expect(api.calls).toHaveLength(0);
  });

  test("a request that changes something must come from our origin", async () => {
    const { api, app } = setup(() => new Response(null, { status: 204 }));
    for (const from of [undefined, "https://evil.example", "null"]) {
      const res = await app.request("/api/v1/threads/1/seen", { method: "POST", headers: { ...cookie(), ...(from ? { origin: from } : {}) } });
      expect(res.status).toBe(403);
    }
    expect(api.calls).toHaveLength(0);

    const res = await app.request("/api/v1/threads/1/seen", {
      method: "POST",
      headers: { ...cookie(), origin, "content-type": "application/json" },
      body: JSON.stringify({ seen: true }),
    });
    expect(res.status).toBe(204);
    expect(api.calls[0]?.method).toBe("POST");
    expect(api.calls[0]?.body).toBe('{"seen":true}');
  });

  test("the API forgetting the session clears the cookie", async () => {
    const { app } = setup(() => new Response('{"title":"Unauthorized"}', { status: 401, headers: { "content-type": "application/problem+json" } }));
    const res = await app.request("/api/v1/me", { headers: cookie() });
    expect(res.status).toBe(401);
    const cleared = res.headers.getSetCookie().find((c) => c.startsWith("__Host-lore_session="));
    expect(cleared).toContain("Max-Age=0");
  });

  test("the API's cookies and hop-by-hop headers stay behind", async () => {
    const { app } = setup(() => new Response("{}", { headers: { "set-cookie": "a=b", "content-type": "application/json", etag: '"v1"' } }));
    const res = await app.request("/api/v1/me", { headers: cookie() });
    expect(res.headers.getSetCookie()).toHaveLength(0);
    expect(res.headers.get("etag")).toBe('"v1"');
  });

  test("an unreachable API is a 502 problem", async () => {
    const { app } = setup(() => {
      throw new Error("connection refused");
    });
    const res = await app.request("/api/v1/me", { headers: cookie() });
    expect(res.status).toBe(502);
    expect(res.headers.get("content-type")).toBe("application/problem+json");
  });

  test("an unreachable API's error is logged without the path or the query", async () => {
    const lines: string[] = [];
    const api = fakeApi((call) => {
      throw new Error(`Unable to connect: ${call.url} (${new URL(call.url).search})`);
    });
    const app = createApp({ config, staticDir: "/nonexistent", log: (_l, msg, attrs) => lines.push(JSON.stringify({ msg, ...attrs })), fetch: api.fetch });
    const res = await app.request("/api/v1/search?q=vault-canary+secret-words&in=comments", { headers: cookie() });
    expect(res.status).toBe(502);
    expect(lines).toHaveLength(1);
    for (const line of lines) {
      expect(line).not.toContain("secret-words");
      expect(line).not.toContain("vault-canary");
      expect(line).not.toContain("/search");
    }
  });

  test("publicApiPaths is what the spec leaves open, less the BFF's own", () => {
    // Operations with `security: []`, read from the spec's text: each
    // path line followed, before the next path, by an empty security.
    const spec = readFileSync(new URL("../../api/openapi.yaml", import.meta.url), "utf8");
    const open = new Set<string>();
    let path = "";
    for (const line of spec.split("\n")) {
      const p = /^ {2}(\/[^:]*):\s*$/.exec(line);
      if (p) {
        path = p[1] ?? "";
      } else if (/^ {6}security: \[\]\s*$/.test(line) && path) {
        open.add(`/api/v1${path}`);
      }
    }
    open.delete("/api/v1/session");
    expect([...publicApiPaths].sort()).toEqual([...open].sort());
  });
});
