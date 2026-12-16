import { createHash, randomBytes, timingSafeEqual } from "node:crypto";

import type { Hono } from "hono";

import type { Config } from "./config";
import { Field, type Logger } from "./log";
import { safeReturnPath } from "./redirect";
import { SealedCookie, type Session } from "./session";
import { sessionPath, type UpstreamFetch } from "./upstream";

// LoginTransaction carries the PKCE verifier, state and return path from
// /auth/github/login to /auth/github/callback, in its own sealed cookie.
interface LoginTransaction {
  verifier: string;
  state: string;
  returnTo: string;
}

// loginTtlSeconds bounds how long a sign-in may sit at GitHub.
const loginTtlSeconds = 600;

// exchangeShareMs is how long a finished code exchange is still shared
// with a duplicate callback.
const exchangeShareMs = 30_000;

// exchangeTimeoutMs bounds the API's half of a sign-in.
const exchangeTimeoutMs = 15_000;

export const callbackPath = "/auth/github/callback";

// signedOutPath is the SPA's page for someone with no session. It is the
// one page that does not ask who the person is.
export const signedOutPath = "/signed-out";

// Exchanged is the API's answer to a sign-in.
type Exchanged = { ok: true; session: Session; expiresAt: number; login: string } | { ok: false; status: number };

export interface AuthDeps {
  config: Config;
  session: SealedCookie<Session>;
  log: Logger;
  fetch: UpstreamFetch;
}

const random = (): string => randomBytes(32).toString("base64url");

function sameString(a: string, b: string): boolean {
  const x = Buffer.from(a);
  const y = Buffer.from(b);
  return x.length === y.length && timingSafeEqual(x, y);
}

// mountAuth adds /auth/github/login, /auth/github/callback and
// /auth/logout: the GitHub App's web flow with state and PKCE. The BFF
// never sees a GitHub token: it hands the code to the API, which holds
// the client secret, and keeps only the session id the API answers with.
export function mountAuth(app: Hono, { config, session, log, fetch: upstream }: AuthDeps): void {
  const login = new SealedCookie<LoginTransaction>("lore_login", config.sessionKeys);
  const redirectUri = new URL(callbackPath, config.publicUrl).toString();
  const sessionUrl = new URL(sessionPath, config.apiUpstream.origin);

  // A browser can reach the callback twice for one sign-in (a prefetch, a
  // double navigation). GitHub redeems a code once, so the exchange is
  // shared per (state, code): the second request gets the first's
  // session rather than an error. Per replica.
  const exchanges = new Map<string, Promise<Exchanged>>();
  const exchangeOnce = (key: string, run: () => Promise<Exchanged>): Promise<Exchanged> => {
    const found = exchanges.get(key);
    if (found) {
      return found;
    }
    const p = run();
    exchanges.set(key, p);
    const forget = () => setTimeout(() => exchanges.delete(key), exchangeShareMs).unref();
    p.then(forget, forget);
    return p;
  };

  const exchange = async (code: string, tx: LoginTransaction, userAgent: string): Promise<Exchanged> => {
    const res = await upstream(sessionUrl, {
      method: "POST",
      headers: { "content-type": "application/json", accept: "application/json" },
      body: JSON.stringify({ code, code_verifier: tx.verifier, redirect_uri: redirectUri, user_agent: userAgent.slice(0, 256) }),
      redirect: "manual",
      signal: AbortSignal.timeout(exchangeTimeoutMs),
    });
    if (res.status !== 201) {
      return { ok: false, status: res.status };
    }
    const body = (await res.json()) as { session_id?: unknown; expires_at?: unknown; user?: { id?: unknown; login?: unknown } };
    const expiresAt = typeof body.expires_at === "string" ? Math.floor(Date.parse(body.expires_at) / 1000) : Number.NaN;
    if (typeof body.session_id !== "string" || typeof body.user?.id !== "number" || !Number.isFinite(expiresAt)) {
      return { ok: false, status: 502 };
    }
    return {
      ok: true,
      session: { uid: body.user.id, sid: body.session_id },
      expiresAt,
      login: typeof body.user.login === "string" ? body.user.login : "",
    };
  };

  const refused = (reason: string) => `${signedOutPath}?reason=${reason}`;

  app.get("/auth/github/login", (c) => {
    const tx: LoginTransaction = {
      verifier: random(),
      state: random(),
      returnTo: safeReturnPath(c.req.query("return_to"), config.publicUrl),
    };
    login.write(c, tx, Math.floor(Date.now() / 1000) + loginTtlSeconds);

    const to = new URL(config.github.authorizeUrl);
    to.searchParams.set("client_id", config.github.clientId);
    to.searchParams.set("redirect_uri", redirectUri);
    to.searchParams.set("state", tx.state);
    to.searchParams.set("code_challenge", createHash("sha256").update(tx.verifier).digest("base64url"));
    to.searchParams.set("code_challenge_method", "S256");
    return c.redirect(to.toString(), 302);
  });

  app.get(callbackPath, async (c) => {
    const tx = login.read(c);
    login.clear(c);
    const code = c.req.query("code") ?? "";
    // No transaction, a state that is not ours, or GitHub reporting that
    // the person declined: nothing is exchanged.
    if (!tx || !sameString(c.req.query("state") ?? "", tx.state) || code === "") {
      return c.redirect(refused(c.req.query("error") === "access_denied" ? "cancelled" : "failed"), 302);
    }

    let result: Exchanged;
    try {
      result = await exchangeOnce(`${tx.state}\n${code}`, () => exchange(code, tx, c.req.header("user-agent") ?? ""));
    } catch (err) {
      log("error", "sign-in: the API is unreachable", { [Field.error]: String(err) });
      return c.redirect(refused("unavailable"), 302);
    }
    if (!result.ok) {
      log("warn", "sign-in refused", { [Field.status]: result.status });
      const reason = result.status === 403 ? "not-allowed" : result.status === 400 ? "failed" : "unavailable";
      return c.redirect(refused(reason), 302);
    }
    session.write(c, result.session, result.expiresAt);
    log("info", "signed in", { [Field.userId]: result.session.uid });
    return c.redirect(tx.returnTo, 302);
  });

  app.post("/auth/logout", async (c) => {
    // CSRF: sign-out is a POST from our own pages only.
    if (c.req.header("origin") !== config.publicUrl.origin) {
      return c.text("forbidden", 403);
    }
    const s = session.read(c);
    session.clear(c);
    if (s) {
      try {
        await upstream(sessionUrl, {
          method: "DELETE",
          headers: { authorization: `Bearer ${s.sid}` },
          redirect: "manual",
          signal: AbortSignal.timeout(exchangeTimeoutMs),
        });
      } catch (err) {
        // The cookie is gone either way; the API's row expires on its own.
        log("warn", "sign-out: the API is unreachable", { [Field.error]: String(err) });
      }
    }
    return c.redirect(signedOutPath, 303);
  });
}
