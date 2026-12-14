import { createHash } from "node:crypto";

import { describe, expect, test } from "bun:test";

import { createApp } from "./app";
import { fakeApi, Jar, origin, quiet, testConfig } from "./testing/env";

const sessionId = `lore_sess_${"s".repeat(43)}`;

const created = () =>
  Response.json(
    { session_id: sessionId, expires_at: new Date(Date.now() + 3600_000).toISOString(), user: { id: 7, login: "alice" } },
    { status: 201 },
  );

function setup(respond: Parameters<typeof fakeApi>[0] = created) {
  const api = fakeApi(respond);
  const app = createApp({ config: testConfig(), staticDir: "/nonexistent", log: quiet, fetch: api.fetch });
  const jar = new Jar();
  const get = async (path: string) => {
    const res = await app.request(path, { headers: jar.header() });
    jar.take(res);
    return res;
  };
  // begin starts a sign-in and returns where GitHub was asked to send
  // the browser.
  const begin = async (returnTo?: string) => {
    const res = await get(`/auth/github/login${returnTo === undefined ? "" : `?return_to=${encodeURIComponent(returnTo)}`}`);
    return new URL(res.headers.get("location") ?? "");
  };
  return { api, app, jar, get, begin };
}

describe("sign-in", () => {
  test("login sends the browser to GitHub with state and a PKCE challenge", async () => {
    const { begin, jar } = setup();
    const to = await begin();
    expect(`${to.origin}${to.pathname}`).toBe("https://github.com/login/oauth/authorize");
    expect(to.searchParams.get("client_id")).toBe("Iv23liTestClientId");
    expect(to.searchParams.get("redirect_uri")).toBe(`${origin}/auth/github/callback`);
    expect(to.searchParams.get("code_challenge_method")).toBe("S256");
    expect(to.searchParams.get("state")?.length).toBeGreaterThanOrEqual(43);
    expect(to.searchParams.get("code_challenge")?.length).toBe(43);
    expect(jar.get("__Host-lore_login")).toBeDefined();
  });

  test("the callback hands the code to the API and keeps only the session", async () => {
    const { begin, get, jar, api } = setup();
    const to = await begin("/review?view=mine");
    const res = await get(`/auth/github/callback?code=the-code&state=${to.searchParams.get("state")}`);
    expect(res.status).toBe(302);
    expect(res.headers.get("location")).toBe("/review?view=mine");

    expect(api.calls).toHaveLength(1);
    const call = api.calls[0];
    expect(call?.method).toBe("POST");
    expect(call?.url.toString()).toBe("http://lore-api.lore.svc:8080/api/v1/session");
    const sent = JSON.parse(call?.body ?? "{}") as Record<string, string>;
    expect(sent.code).toBe("the-code");
    expect(sent.redirect_uri).toBe(`${origin}/auth/github/callback`);
    // The verifier the API is given is the one the challenge was made from.
    expect(createHash("sha256").update(sent.code_verifier ?? "").digest("base64url")).toBe(to.searchParams.get("code_challenge") ?? "");

    expect(jar.get("__Host-lore_login")).toBeUndefined();
    const cookie = jar.get("__Host-lore_session") ?? "";
    expect(cookie).not.toBe("");
    expect(cookie).not.toContain(sessionId);
    const set = res.headers.getSetCookie().find((c) => c.startsWith("__Host-lore_session=")) ?? "";
    for (const attr of ["HttpOnly", "Secure", "SameSite=Lax", "Path=/"]) {
      expect(set).toContain(attr);
    }
    expect(set).not.toContain("Domain");
  });

  test("a state that is not ours exchanges nothing", async () => {
    const { begin, get, api, jar } = setup();
    await begin();
    const res = await get("/auth/github/callback?code=the-code&state=someone-elses");
    expect(res.headers.get("location")).toBe("/signed-out?reason=failed");
    expect(api.calls).toHaveLength(0);
    expect(jar.get("__Host-lore_session")).toBeUndefined();
  });

  test("a callback nobody started exchanges nothing", async () => {
    const { get, api } = setup();
    const res = await get("/auth/github/callback?code=the-code&state=x");
    expect(res.headers.get("location")).toBe("/signed-out?reason=failed");
    expect(api.calls).toHaveLength(0);
  });

  test("declining at GitHub is a cancelled sign-in", async () => {
    const { begin, get, api } = setup();
    const to = await begin();
    const res = await get(`/auth/github/callback?error=access_denied&state=${to.searchParams.get("state")}`);
    expect(res.headers.get("location")).toBe("/signed-out?reason=cancelled");
    expect(api.calls).toHaveLength(0);
  });

  test.each([
    [403, "not-allowed"],
    [400, "failed"],
    [503, "unavailable"],
  ])("the API answering %p is reason %p, with no session", async (status, reason) => {
    const { begin, get, jar } = setup(() => new Response(null, { status }));
    const to = await begin();
    const res = await get(`/auth/github/callback?code=c&state=${to.searchParams.get("state")}`);
    expect(res.headers.get("location")).toBe(`/signed-out?reason=${reason}`);
    expect(jar.get("__Host-lore_session")).toBeUndefined();
  });

  test("an unreachable API is reason unavailable", async () => {
    const { begin, get } = setup(() => {
      throw new Error("connection refused");
    });
    const to = await begin();
    const res = await get(`/auth/github/callback?code=c&state=${to.searchParams.get("state")}`);
    expect(res.headers.get("location")).toBe("/signed-out?reason=unavailable");
  });

  test("the return path cannot leave the origin", async () => {
    for (const bad of ["https://evil.example/", "//evil.example", "/\\evil.example", "/auth/logout"]) {
      const { begin, get } = setup();
      const to = await begin(bad);
      const res = await get(`/auth/github/callback?code=c&state=${to.searchParams.get("state")}`);
      expect(res.headers.get("location")).toBe("/");
    }
  });

  test("a second callback for the same code shares the first exchange", async () => {
    const { begin, app, jar, api } = setup();
    const to = await begin();
    const path = `/auth/github/callback?code=c&state=${to.searchParams.get("state")}`;
    const headers = jar.header();
    const [a, b] = await Promise.all([app.request(path, { headers }), app.request(path, { headers })]);
    expect(a.headers.get("location")).toBe("/");
    expect(b.headers.get("location")).toBe("/");
    expect(api.calls).toHaveLength(1);
  });
});

describe("sign-out", () => {
  async function signedIn() {
    const s = setup((call) => (call.method === "DELETE" ? new Response(null, { status: 204 }) : created()));
    const to = await s.begin();
    await s.get(`/auth/github/callback?code=c&state=${to.searchParams.get("state")}`);
    return s;
  }

  test("a POST from our origin ends the session here and at the API", async () => {
    const { app, jar, api } = await signedIn();
    const res = await app.request("/auth/logout", { method: "POST", headers: { ...jar.header(), origin } });
    jar.take(res);
    expect(res.status).toBe(303);
    expect(res.headers.get("location")).toBe("/signed-out");
    expect(jar.get("__Host-lore_session")).toBeUndefined();
    const del = api.calls.find((c) => c.method === "DELETE");
    expect(del?.url.pathname).toBe("/api/v1/session");
    expect(del?.headers.get("authorization")).toBe(`Bearer ${sessionId}`);
  });

  test.each([undefined, "https://evil.example", "null", "https://lore.test.evil.example"])("origin %p is refused", async (from) => {
    const { app, jar, api } = await signedIn();
    const res = await app.request("/auth/logout", { method: "POST", headers: { ...jar.header(), ...(from ? { origin: from } : {}) } });
    expect(res.status).toBe(403);
    expect(api.calls.some((c) => c.method === "DELETE")).toBe(false);
  });

  test("the cookie goes even when the API cannot be reached", async () => {
    const s = setup((call) => {
      if (call.method === "DELETE") {
        throw new Error("connection refused");
      }
      return created();
    });
    const to = await s.begin();
    await s.get(`/auth/github/callback?code=c&state=${to.searchParams.get("state")}`);
    const res = await s.app.request("/auth/logout", { method: "POST", headers: { ...s.jar.header(), origin } });
    s.jar.take(res);
    expect(res.status).toBe(303);
    expect(s.jar.get("__Host-lore_session")).toBeUndefined();
  });
});
