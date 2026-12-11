import { fileURLToPath } from "node:url";

import { Hono } from "hono";

import type { Config } from "./config";
import { mountHealth } from "./health";
import { mountStatic, securityHeaders } from "./static";

export interface AppDeps {
  config: Config;
  // staticDir is the SPA build, ui/dist by default.
  staticDir?: string;
}

const defaultStaticDir = fileURLToPath(new URL("../dist", import.meta.url));

// createApp builds the BFF; main.ts binds it to a port. Sign-in, the
// session and the /api proxy mount here, before the static catch-all,
// when they exist.
export function createApp({ staticDir = defaultStaticDir }: AppDeps): Hono {
  const app = new Hono();
  app.use(securityHeaders);
  mountHealth(app);
  mountStatic(app, { dir: staticDir });
  return app;
}
