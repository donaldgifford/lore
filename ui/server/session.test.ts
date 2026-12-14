import { describe, expect, test } from "bun:test";

import { deriveKey } from "./config";
import { SealedCookie } from "./session";

const key = (s: string) => deriveKey(s.repeat(32));
const soon = () => Math.floor(Date.now() / 1000) + 60;

describe("SealedCookie", () => {
  test("what is sealed opens again, and is not readable in between", () => {
    const cookie = new SealedCookie<{ sid: string }>("lore_session", [key("a")]);
    const token = cookie.seal({ sid: "lore_sess_secret" }, soon());
    expect(token).not.toContain("lore_sess_secret");
    expect(Buffer.from(token, "base64url").toString("latin1")).not.toContain("lore_sess_secret");
    expect(cookie.open(token)).toEqual({ sid: "lore_sess_secret" });
  });

  test("an expired, altered or truncated token does not open", () => {
    const cookie = new SealedCookie<{ n: number }>("lore_session", [key("a")]);
    expect(cookie.open(cookie.seal({ n: 1 }, Math.floor(Date.now() / 1000) - 1))).toBeUndefined();
    const token = cookie.seal({ n: 1 }, soon());
    const raw = Buffer.from(token, "base64url");
    raw[raw.length - 20] = (raw[raw.length - 20] as number) ^ 1;
    expect(cookie.open(raw.toString("base64url"))).toBeUndefined();
    expect(cookie.open(token.slice(0, 20))).toBeUndefined();
    expect(cookie.open("")).toBeUndefined();
  });

  test("a token sealed for one cookie does not open as another", () => {
    const keys = [key("a")];
    const login = new SealedCookie<{ n: number }>("lore_login", keys);
    const session = new SealedCookie<{ n: number }>("lore_session", keys);
    expect(session.open(login.seal({ n: 1 }, soon()))).toBeUndefined();
  });

  test("an old key still opens; a key that was never configured does not", () => {
    const old = new SealedCookie<{ n: number }>("lore_session", [key("o")]);
    const token = old.seal({ n: 7 }, soon());
    expect(new SealedCookie<{ n: number }>("lore_session", [key("n"), key("o")]).open(token)).toEqual({ n: 7 });
    expect(new SealedCookie<{ n: number }>("lore_session", [key("n")]).open(token)).toBeUndefined();
  });
});
