import { fileURLToPath } from "node:url";

import { Hono } from "hono";

import { mountAuth } from "./auth";
import type { Config } from "./config";
import { mountHealth } from "./health";
import { jsonLogger, type Logger } from "./log";
import { mountProxy } from "./proxy";
import { sessionCookie } from "./session";
import { mountStatic, securityHeaders } from "./static";
import { serverSpans } from "./tracing";
import type { UpstreamFetch } from "./upstream";

export interface AppDeps {
  config: Config;
  // staticDir is the SPA build, ui/dist by default.
  staticDir?: string;
  log?: Logger;
  // fetch reaches the API; tests replace it.
  fetch?: UpstreamFetch;
}

const defaultStaticDir = fileURLToPath(new URL("../dist", import.meta.url));

// createApp builds the BFF; main.ts binds it to a port. Sign-in and the
// /api proxy mount before the static catch-all.
export function createApp({ config, staticDir = defaultStaticDir, log = jsonLogger, fetch: upstream = fetch }: AppDeps): Hono {
  const app = new Hono();
  const session = sessionCookie(config.sessionKeys);
  app.use(serverSpans());
  app.use(securityHeaders);
  mountHealth(app, { config, log, fetch: upstream });
  mountAuth(app, { config, session, log, fetch: upstream });
  mountProxy(app, { config, session, log, fetch: upstream });
  mountStatic(app, { dir: staticDir });
  return app;
}
