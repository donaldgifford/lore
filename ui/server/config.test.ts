import { describe, expect, test } from "bun:test";

import { ConfigError, loadConfig } from "./config";
import { testEnv } from "./testing/env";

const problemsOf = (env: Record<string, string | undefined>): string[] => {
  try {
    loadConfig(env);
  } catch (e) {
    if (e instanceof ConfigError) {
      return e.problems;
    }
    throw e;
  }
  return [];
};

describe("loadConfig", () => {
  test("a complete environment loads, with defaults", () => {
    const cfg = loadConfig(testEnv);
    expect(cfg.port).toBe(3000);
    expect(cfg.apiUpstream.origin).toBe("http://lore-api.lore.svc:8080");
    expect(cfg.publicUrl.origin).toBe("https://lore.test");
    expect(cfg.github.clientId).toBe("Iv23liTestClientId");
    expect(cfg.github.authorizeUrl.toString()).toBe("https://github.com/login/oauth/authorize");
    expect(cfg.sessionKeys).toHaveLength(1);
    expect(cfg.sessionKeys[0]).toHaveLength(32);
  });

  test("PORT is read from the environment", () => {
    expect(loadConfig({ ...testEnv, PORT: "8081" }).port).toBe(8081);
    expect(loadConfig({ ...testEnv, PORT: "" }).port).toBe(3000);
  });

  test.each(["0", "65536", "http", "30.5"])("PORT %p is refused", (port) => {
    expect(() => loadConfig({ ...testEnv, PORT: port })).toThrow(ConfigError);
  });

  test("every missing variable is reported at once", () => {
    const problems = problemsOf({});
    for (const name of ["API_UPSTREAM", "PUBLIC_URL", "GITHUB_CLIENT_ID", "UI_SESSION_KEYS"]) {
      expect(problems.some((p) => p.startsWith(name))).toBe(true);
    }
  });

  test("PUBLIC_URL is an https origin, or localhost", () => {
    expect(problemsOf({ ...testEnv, PUBLIC_URL: "http://lore.test" })).toHaveLength(1);
    expect(problemsOf({ ...testEnv, PUBLIC_URL: "https://lore.test/app" })).toHaveLength(1);
    expect(problemsOf({ ...testEnv, PUBLIC_URL: "http://localhost:5173" })).toHaveLength(0);
  });

  test("a short session key is refused, and several keys rotate", () => {
    expect(problemsOf({ ...testEnv, UI_SESSION_KEYS: "too-short" })).toHaveLength(1);
    const cfg = loadConfig({ ...testEnv, UI_SESSION_KEYS: `${"n".repeat(32)}, ${"o".repeat(32)}` });
    expect(cfg.sessionKeys).toHaveLength(2);
    expect(cfg.sessionKeys[0]).not.toEqual(cfg.sessionKeys[1]);
  });

  test("the authorize URL can point at another GitHub", () => {
    const cfg = loadConfig({ ...testEnv, GITHUB_AUTHORIZE_URL: "https://ghe.example/login/oauth/authorize" });
    expect(cfg.github.authorizeUrl.host).toBe("ghe.example");
    expect(problemsOf({ ...testEnv, GITHUB_AUTHORIZE_URL: "ftp://x" })).toHaveLength(1);
  });
});
