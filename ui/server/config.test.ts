import { expect, test } from "bun:test";

import { ConfigError, loadConfig } from "./config";

test("PORT defaults to 3000", () => {
  expect(loadConfig({})).toEqual({ port: 3000 });
  expect(loadConfig({ PORT: "" })).toEqual({ port: 3000 });
});

test("PORT is read from the environment", () => {
  expect(loadConfig({ PORT: "8081" })).toEqual({ port: 8081 });
});

test.each(["0", "65536", "http", "30.5"])("PORT %p is refused", (port) => {
  expect(() => loadConfig({ PORT: port })).toThrow(ConfigError);
});
