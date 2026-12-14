// The BFF's configuration, read once from the environment at start.

import { hkdfSync } from "node:crypto";

export interface Config {
  port: number;
  // apiUpstream is the lore api Service. The proxy forwards nowhere else.
  apiUpstream: URL;
  // publicUrl is the origin browsers use: the callback is built from it
  // and Origin is checked against it.
  publicUrl: URL;
  // sessionKeys are HKDF-derived AES-256-GCM keys, newest first: the
  // first seals, every one opens, so a key can be rotated in.
  sessionKeys: Uint8Array[];
  github: {
    // clientId is the GitHub App's client id. It is public.
    clientId: string;
    // authorizeUrl is where a sign-in sends the browser.
    authorizeUrl: URL;
  };
}

// ConfigError carries every problem found, so a bad deployment is fixed
// in one pass.
export class ConfigError extends Error {
  constructor(readonly problems: string[]) {
    super(`invalid configuration: ${problems.join("; ")}`);
    this.name = "ConfigError";
  }
}

const defaultPort = 3000;
const defaultAuthorizeUrl = "https://github.com/login/oauth/authorize";

// minKeyBytes is the least secret a session key is derived from.
export const minKeyBytes = 32;

const keyInfo = "lore-ui sealed cookie v1";

// deriveKey turns a configured secret into an AES-256-GCM key.
export function deriveKey(secret: string): Uint8Array {
  return new Uint8Array(hkdfSync("sha256", secret, new Uint8Array(0), keyInfo, 32));
}

function isLoopback(u: URL): boolean {
  return u.hostname === "localhost" || u.hostname === "127.0.0.1" || u.hostname === "[::1]";
}

export function loadConfig(env: Record<string, string | undefined>): Config {
  const problems: string[] = [];

  let port = defaultPort;
  const rawPort = env.PORT;
  if (rawPort !== undefined && rawPort !== "") {
    port = Number(rawPort);
    if (!Number.isInteger(port) || port < 1 || port > 65535) {
      problems.push(`PORT must be an integer between 1 and 65535, got "${rawPort}"`);
    }
  }

  const url = (name: string, fallback?: string): URL | undefined => {
    const raw = env[name] || fallback;
    if (!raw) {
      problems.push(`${name} is required`);
      return undefined;
    }
    let u: URL;
    try {
      u = new URL(raw);
    } catch {
      problems.push(`${name} is not a URL: "${raw}"`);
      return undefined;
    }
    if (u.protocol !== "http:" && u.protocol !== "https:") {
      problems.push(`${name} must be an http or https URL`);
      return undefined;
    }
    return u;
  };

  const apiUpstream = url("API_UPSTREAM");
  const publicUrl = url("PUBLIC_URL");
  if (publicUrl && (publicUrl.pathname !== "/" || publicUrl.search || publicUrl.hash)) {
    problems.push("PUBLIC_URL must be an origin with no path, query or fragment");
  }
  if (publicUrl && publicUrl.protocol !== "https:" && !isLoopback(publicUrl)) {
    problems.push("PUBLIC_URL must be https: the session cookie is Secure (http is allowed on localhost only)");
  }
  const authorizeUrl = url("GITHUB_AUTHORIZE_URL", defaultAuthorizeUrl);

  const clientId = env.GITHUB_CLIENT_ID ?? "";
  if (clientId === "") {
    problems.push("GITHUB_CLIENT_ID is required: the GitHub App's client id");
  }

  const keys = (env.UI_SESSION_KEYS ?? "")
    .split(",")
    .map((k) => k.trim())
    .filter(Boolean);
  if (keys.length === 0) {
    problems.push("UI_SESSION_KEYS is required: a comma-separated list, newest first");
  }
  keys.forEach((k, i) => {
    if (new TextEncoder().encode(k).length < minKeyBytes) {
      problems.push(`UI_SESSION_KEYS entry ${i + 1} is shorter than ${minKeyBytes} bytes`);
    }
  });

  if (problems.length > 0 || !apiUpstream || !publicUrl || !authorizeUrl) {
    throw new ConfigError(problems);
  }
  return { port, apiUpstream, publicUrl, sessionKeys: keys.map(deriveKey), github: { clientId, authorizeUrl } };
}
