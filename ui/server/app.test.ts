import { afterAll, beforeAll, describe, expect, test } from "bun:test";
import { mkdirSync, mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";

import { createApp } from "./app";
import { fakeApi, quiet, testConfig } from "./testing/env";
import { contentSecurityPolicy } from "./static";

let base: string;
let dist: string;

beforeAll(() => {
  base = mkdtempSync(join(tmpdir(), "lore-ui-"));
  dist = join(base, "dist");
  mkdirSync(join(dist, "assets"), { recursive: true });
  writeFileSync(join(dist, "index.html"), "<!doctype html><div id=root></div>");
  writeFileSync(join(dist, "assets", "app-3f2a1b.js"), "console.log(1)");
  writeFileSync(join(dist, "favicon.svg"), "<svg/>");
  writeFileSync(join(base, "secret.txt"), "outside the root");
});

afterAll(() => rmSync(base, { recursive: true, force: true }));

const api = fakeApi(() => new Response("ok"));
const get = (path: string, staticDir = dist) => createApp({ config: testConfig(), staticDir, log: quiet, fetch: api.fetch }).request(path);

describe("health", () => {
  test("/healthz answers ok", async () => {
    const res = await get("/healthz");
    expect(res.status).toBe(200);
    expect(await res.text()).toBe("ok");
  });

  test("/readyz follows the API's /healthz", async () => {
    const up = await get("/readyz");
    expect(up.status).toBe(200);
    expect(await up.json()).toEqual({ upstream: true });

    const down = fakeApi(() => new Response("no", { status: 503 }));
    const res = await createApp({ config: testConfig(), staticDir: dist, log: quiet, fetch: down.fetch }).request("/readyz");
    expect(res.status).toBe(503);
    expect(down.calls[0]?.url.toString()).toBe("http://lore-api.lore.svc:8080/healthz");
  });
});

describe("static", () => {
  test("every response carries the security headers", async () => {
    for (const path of ["/", "/healthz", "/api/nope"]) {
      const res = await get(path);
      expect(res.headers.get("content-security-policy")).toBe(contentSecurityPolicy);
      expect(res.headers.get("x-content-type-options")).toBe("nosniff");
      expect(res.headers.get("referrer-policy")).toBe("same-origin");
    }
  });

  test("an app path gets index.html, never cached", async () => {
    for (const path of ["/", "/index.html", "/threads", "/t/acme/web/42"]) {
      const res = await get(path);
      expect(res.status).toBe(200);
      expect(res.headers.get("content-type")).toBe("text/html; charset=utf-8");
      expect(res.headers.get("cache-control")).toBe("no-cache");
      expect(await res.text()).toContain("id=root");
    }
  });

  test("a hashed asset is immutable; a root file is cached briefly", async () => {
    const asset = await get("/assets/app-3f2a1b.js");
    expect(asset.status).toBe(200);
    expect(asset.headers.get("cache-control")).toBe("public, max-age=31536000, immutable");
    const icon = await get("/favicon.svg");
    expect(icon.status).toBe(200);
    expect(icon.headers.get("cache-control")).toBe("public, max-age=3600");
  });

  test("a missing asset and a server prefix are 404, not the app", async () => {
    for (const path of ["/assets/missing.js", "/auth/login", "/ui/config"]) {
      expect((await get(path)).status).toBe(404);
    }
  });

  test("a path cannot leave the build directory", async () => {
    for (const path of ["/assets/..%2f..%2fsecret.txt", "/..%2fsecret.txt", "/%2e%2e/secret.txt", "/assets/%00"]) {
      const res = await get(path);
      expect(await res.text()).not.toContain("outside the root");
    }
  });

  test("without a build the app answers 503", async () => {
    const res = await get("/", join(base, "nowhere"));
    expect(res.status).toBe(503);
  });
});
