import { createCipheriv, createDecipheriv, randomBytes } from "node:crypto";

import type { Context } from "hono";
import { deleteCookie, getCookie, setCookie } from "hono/cookie";

// Session is what the browser holds for a signed-in person: who they
// are and which session of theirs this is. The session id is the API's
// credential; no GitHub token ever reaches the BFF or the browser.
export interface Session {
  // uid is the person's GitHub user id.
  uid: number;
  // sid is the session id the API issued.
  sid: string;
}

const ivBytes = 12;
const tagBytes = 16;

// SealedCookie keeps one encrypted value (AES-256-GCM, bound to the
// cookie's name) in a __Host- cookie.
export class SealedCookie<T extends object> {
  // name excludes the __Host- prefix, which hono adds.
  constructor(
    private readonly name: string,
    private readonly keys: Uint8Array[],
  ) {
    if (keys.length === 0) {
      throw new Error("SealedCookie needs at least one key");
    }
  }

  // seal encrypts value under the newest key, expiring at expiresAt
  // (epoch seconds).
  seal(value: T, expiresAt: number): string {
    const iv = randomBytes(ivBytes);
    const cipher = createCipheriv("aes-256-gcm", this.keys[0] as Uint8Array, iv);
    cipher.setAAD(Buffer.from(this.name));
    const body = Buffer.concat([cipher.update(JSON.stringify({ v: value, exp: expiresAt }), "utf8"), cipher.final()]);
    return Buffer.concat([iv, body, cipher.getAuthTag()]).toString("base64url");
  }

  // open tries every key; undefined when none opens the token, or it was
  // tampered with, sealed for another cookie, or has expired.
  open(token: string, now = Date.now()): T | undefined {
    const raw = Buffer.from(token, "base64url");
    if (raw.length <= ivBytes + tagBytes) {
      return undefined;
    }
    const iv = raw.subarray(0, ivBytes);
    const body = raw.subarray(ivBytes, raw.length - tagBytes);
    const tag = raw.subarray(raw.length - tagBytes);
    for (const key of this.keys) {
      try {
        const decipher = createDecipheriv("aes-256-gcm", key, iv);
        decipher.setAAD(Buffer.from(this.name));
        decipher.setAuthTag(tag);
        const text = Buffer.concat([decipher.update(body), decipher.final()]).toString("utf8");
        const parsed = JSON.parse(text) as { v?: T; exp?: number };
        if (typeof parsed.exp !== "number" || parsed.exp * 1000 <= now) {
          return undefined;
        }
        return parsed.v;
      } catch {
        // The next key, if any.
      }
    }
    return undefined;
  }

  write(c: Context, value: T, expiresAt: number): void {
    const maxAge = Math.max(0, expiresAt - Math.floor(Date.now() / 1000));
    setCookie(c, this.name, this.seal(value, expiresAt), attrs(maxAge));
  }

  read(c: Context): T | undefined {
    const token = getCookie(c, this.name, "host");
    return token === undefined ? undefined : this.open(token);
  }

  clear(c: Context): void {
    deleteCookie(c, this.name, attrs(0));
  }
}

// attrs are a __Host- cookie's: HttpOnly, Secure, SameSite=Lax, Path=/,
// no Domain.
function attrs(maxAge: number) {
  return { prefix: "host", httpOnly: true, secure: true, sameSite: "Lax", path: "/", maxAge } as const;
}

// sessionCookie is the signed-in session, __Host-lore_session.
export function sessionCookie(keys: Uint8Array[]): SealedCookie<Session> {
  return new SealedCookie<Session>("lore_session", keys);
}
