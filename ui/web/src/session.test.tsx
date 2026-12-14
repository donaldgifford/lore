// The DOM must exist before the overlays and user-event load: keep this first.
import { withDOM } from "../testing/dom";

import { describe, expect, mock, test } from "bun:test";
import { cleanup, render } from "@testing-library/react";
import userEvent from "@testing-library/user-event";

import { AppHarness, appRouter, signedIn, testMe } from "../testing/app";
import type { SessionSource } from "./session";

withDOM(cleanup);

function mount(session: SessionSource, initial = "/") {
  return render(<AppHarness router={appRouter(initial)} session={session} />);
}

// loading is a session that has to be asked for.
const loading = (over: Partial<SessionSource>): SessionSource => ({ load: () => Promise.resolve(testMe), signIn: () => {}, signOut: () => {}, ...over });

describe("the session", () => {
  test("nothing of the app renders until the person is known", async () => {
    let answer: (me: typeof testMe) => void = () => {};
    const { findByRole, queryByRole } = mount(loading({ load: () => new Promise((resolve) => (answer = resolve)) }));
    expect(await findByRole("status")).toBeTruthy();
    expect(queryByRole("navigation", { name: "Primary" })).toBeNull();
    answer(testMe);
    expect(await findByRole("navigation", { name: "Primary" })).toBeTruthy();
  });

  test("nobody signed in is sent to sign in, and sees none of the app", async () => {
    const signIn = mock(() => {});
    const { findByText, queryByRole } = mount(loading({ load: () => Promise.resolve(undefined), signIn }));
    expect(await findByText("Signing you in")).toBeTruthy();
    expect(signIn).toHaveBeenCalledTimes(1);
    expect(queryByRole("navigation", { name: "Primary" })).toBeNull();
  });

  test("a failure to ask is an error with a retry, not a sign-in", async () => {
    const signIn = mock(() => {});
    let calls = 0;
    const load = () => (++calls === 1 ? Promise.reject(new Error("lore answered 503")) : Promise.resolve(testMe));
    const { findByText, findByRole } = mount(loading({ load, signIn }));
    expect(await findByText("lore answered 503")).toBeTruthy();
    expect(signIn).not.toHaveBeenCalled();
    await userEvent.click(await findByRole("button", { name: /retry/i }));
    expect(await findByRole("navigation", { name: "Primary" })).toBeTruthy();
  });

  test("the sidebar's foot names the person and signs them out", async () => {
    const signOut = mock(() => {});
    const { findByRole, findByText } = mount(signedIn({ signOut }));
    const account = await findByRole("button", { name: /Account:/ });
    expect(account.textContent).toContain("Alice Example");
    expect(account.textContent).toContain("@alice");
    await userEvent.click(account);
    expect(await findByText("Signed in as alice")).toBeTruthy();
    await userEvent.click(await findByRole("menuitem", { name: "Sign out" }));
    expect(signOut).toHaveBeenCalledTimes(1);
  });

  test("an admin is marked as one", async () => {
    const { findByRole } = mount(signedIn({ initial: { ...testMe, admin: true } }));
    expect((await findByRole("button", { name: /Account:/ })).textContent).toContain("admin");
  });

  test("someone who may see no repository is told so, in place of the inbox", async () => {
    const { findByText, getByRole, queryByRole } = mount(signedIn({ initial: { ...testMe, visible_repositories: 0 } }));
    expect(await findByText("No repositories visible")).toBeTruthy();
    expect(getByRole("navigation", { name: "Primary" })).toBeTruthy();
    expect(queryByRole("table")).toBeNull();
  });
});

describe("the signed-out page", () => {
  test("it asks nothing of the session and links to sign-in", async () => {
    const load = mock(() => Promise.resolve(testMe));
    const { findByText, getByText, queryByRole } = mount(loading({ load }), "/signed-out");
    expect(await findByText("You are signed out")).toBeTruthy();
    expect(getByText("Sign in with GitHub").closest("a")?.getAttribute("href")).toBe("/auth/github/login");
    expect(queryByRole("navigation", { name: "Primary" })).toBeNull();
    expect(load).not.toHaveBeenCalled();
  });

  test.each([
    ["not-allowed", "This account cannot sign in"],
    ["cancelled", "Sign-in cancelled"],
    ["failed", "Sign-in did not finish"],
    ["unavailable", "lore could not sign you in"],
    ["something-new", "You are signed out"],
  ])("reason %p reads %p", async (reason, title) => {
    const { findByText } = mount(signedIn(), `/signed-out?reason=${reason}`);
    expect(await findByText(title)).toBeTruthy();
  });
});
