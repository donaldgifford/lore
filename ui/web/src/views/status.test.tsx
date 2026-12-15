// The DOM must exist before the overlays and user-event load: keep this first.
import { withDOM } from "../../testing/dom";

import { describe, expect, test } from "bun:test";
import { cleanup, render, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";

import { fakeApi, type FakeApiOptions } from "../../testing/api";
import { AppHarness, appRouter, signedIn, testMe } from "../../testing/app";
import type { SessionSource } from "../session";

withDOM(cleanup);

const user = () => userEvent.setup({ pointerEventsCheck: 0, document });

function mount(initial: string, session: SessionSource, opts: FakeApiOptions = {}) {
  const router = appRouter(initial);
  const api = fakeApi(opts);
  return { router, api, ...render(<AppHarness router={router} api={api} session={session} />) };
}

// nobody is no session: the status page must not send them to sign in.
const nobody = (sent: { signIn: number }): SessionSource => ({
  load: () => Promise.resolve(undefined),
  signIn: () => sent.signIn++,
  signOut: () => {},
});

describe("the status page", () => {
  test("anyone sees it, and nobody is sent to sign in", async () => {
    const sent = { signIn: 0 };
    const { findByText, getByText, api } = mount("/status", nobody(sent));
    expect(await findByText("All systems operational")).toBeTruthy();
    expect(getByText("Webhooks")).toBeTruthy();
    expect(getByText("Postgres")).toBeTruthy();
    expect(sent.signIn).toBe(0);
    expect(api.requests.some((r) => r.startsWith("/api/v1/status/sync"))).toBe(false);
  });

  test("before the first check everything is unknown", async () => {
    const { findByText } = mount("/status", nobody({ signIn: 0 }), {
      status: { state: "unknown", components: [{ id: "sync", state: "unknown", summary: "not checked yet" }] },
    });
    expect(await findByText("Status not yet available")).toBeTruthy();
    expect(await findByText(/Not checked yet/)).toBeTruthy();
  });

  test("one component down shows as a disruption", async () => {
    const { findByText, container } = mount("/status", nobody({ signIn: 0 }), {
      status: { state: "down", checked_at: new Date(0).toISOString(), components: [{ id: "sync", state: "down", summary: "work has waited over an hour" }] },
    });
    expect(await findByText("Service disruption")).toBeTruthy();
    expect(container.querySelector('[data-component="Sync"]')?.getAttribute("data-state")).toBe("down");
  });

  test("an admin also sees each installation and repository", async () => {
    const { findByRole } = mount("/status", signedIn({ initial: { ...testMe, admin: true } }));
    const section = await findByRole("region", { name: "Installations" });
    expect(await within(section).findByText("acme-platform/gateway")).toBeTruthy();
    expect(within(section).getByText("running")).toBeTruthy();
  });

  test("a person who is not an admin does not ask for the detail", async () => {
    const { findByText, api, queryByRole } = mount("/status", signedIn());
    expect(await findByText("All systems operational")).toBeTruthy();
    expect(queryByRole("region", { name: "Installations" })).toBeNull();
    expect(api.requests.some((r) => r.startsWith("/api/v1/status/sync"))).toBe(false);
  });

  test("the account menu and the signed-out page lead to it", async () => {
    const { findByRole, router } = mount("/", signedIn());
    await user().click(await findByRole("button", { name: /Account/ }));
    await user().click(await findByRole("menuitem", { name: "Status" }));
    await waitFor(() => expect(router.state.location.pathname).toBe("/status"));

    cleanup();
    const out = mount("/signed-out", nobody({ signIn: 0 }));
    expect((await out.findByText("lore's status")).closest("a")?.getAttribute("href")).toBe("/status");
  });
});
