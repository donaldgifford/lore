// Serves the built SPA (ui/dist) against the fixtures, behind the BFF's
// own security headers: the app as a browser gets it, with nobody to
// sign in and no API to run. It is for looking at a screen by hand and
// for screenshots.
//
//   bun run build && bun scripts/fixtures-server.ts
//   THEME=light PORT=4174 bun scripts/fixtures-server.ts
//
// THEME=light serves the page without the `dark` class the design
// system's dark theme hangs on.
import { readFile } from "node:fs/promises";

import { Hono } from "hono";

import { mountStatic, securityHeaders } from "../server/static";
import { fakeApi } from "../web/testing/api";
import { ME } from "../web/testing/fixtures";

const dir = "dist";
const port = Number(process.env.PORT ?? 4173);
const light = process.env.THEME === "light";

const api = fakeApi({ partial: ["donaldgifford/boop/73"] });
const app = new Hono();
app.use(securityHeaders);
app.get("/api/v1/me", (c) => c.json({ id: 1, login: ME, name: "Donald Gifford", avatar_url: "", admin: true, visible_repositories: 6 }));
app.all("/api/v1/*", (c) => api.fetch(c.req.raw));
if (light) {
  const html = (await readFile(`${dir}/index.html`, "utf8")).replace(' class="dark"', "");
  app.get("*", async (c, next) => (c.req.path.startsWith("/assets/") ? next() : c.html(html)));
}
mountStatic(app, { dir });

Bun.serve({ port, fetch: app.fetch });
console.log(`fixtures on http://localhost:${port} (${light ? "light" : "dark"})`);
