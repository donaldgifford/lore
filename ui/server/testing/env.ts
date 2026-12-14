import { type Config, loadConfig } from "../config";
import { discardLogger } from "../log";
import type { UpstreamFetch } from "../upstream";

// testEnv is a complete, valid environment for the BFF.
export const testEnv = {
  API_UPSTREAM: "http://lore-api.lore.svc:8080",
  PUBLIC_URL: "https://lore.test",
  UI_SESSION_KEYS: "a-session-secret-of-at-least-32-bytes!!",
  GITHUB_CLIENT_ID: "Iv23liTestClientId",
} as const;

export const origin = testEnv.PUBLIC_URL;

export function testConfig(env: Record<string, string | undefined> = {}): Config {
  return loadConfig({ ...testEnv, ...env });
}

// Call is one request the BFF made of the API.
export interface Call {
  url: URL;
  method: string;
  headers: Headers;
  body: string;
}

// fakeApi stands in for the API: it records what it was asked and
// answers with whatever respond returns.
export function fakeApi(respond: (call: Call) => Response | Promise<Response>): { fetch: UpstreamFetch; calls: Call[] } {
  const calls: Call[] = [];
  const fetch: UpstreamFetch = async (url, init) => {
    const body = init.body;
    const call: Call = {
      url,
      method: init.method ?? "GET",
      headers: new Headers(init.headers),
      body: typeof body === "string" ? body : body instanceof ArrayBuffer ? new TextDecoder().decode(body) : "",
    };
    calls.push(call);
    return respond(call);
  };
  return { fetch, calls };
}

// Jar is a browser's cookies for the BFF's origin.
export class Jar {
  private readonly cookies = new Map<string, string>();

  // take stores what a response set, and drops what it expired.
  take(res: Response): void {
    for (const line of res.headers.getSetCookie()) {
      const [pair = "", ...attrs] = line.split(";");
      const eq = pair.indexOf("=");
      const name = pair.slice(0, eq).trim();
      const value = pair.slice(eq + 1).trim();
      const expired = attrs.some((a) => /^\s*max-age=0\s*$/i.test(a)) || value === "";
      if (expired) {
        this.cookies.delete(name);
      } else {
        this.cookies.set(name, value);
      }
    }
  }

  get(name: string): string | undefined {
    return this.cookies.get(name);
  }

  header(): Record<string, string> {
    if (this.cookies.size === 0) {
      return {};
    }
    return { cookie: [...this.cookies].map(([k, v]) => `${k}=${v}`).join("; ") };
  }
}

export const quiet = discardLogger;
