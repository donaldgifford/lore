import type { Hono } from "hono";

// mountHealth adds /healthz (the process is up) and /readyz. Readiness
// has nothing to wait on yet: it gains the API upstream probe when the
// proxy lands.
export function mountHealth(app: Hono): void {
  app.get("/healthz", (c) => c.text("ok"));
  app.get("/readyz", (c) => c.text("ok", 200, { "cache-control": "no-store" }));
}
