// The DOM must exist before the overlays and user-event load: keep this first.
import { withDOM } from "../../testing/dom";

import { describe, expect, test } from "bun:test";
import { cleanup, render, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";

import { AppHarness, appRouter } from "../../testing/app";
import { PULLS, VIEWS } from "../mock/data";

withDOM(cleanup);

const user = () => userEvent.setup({ pointerEventsCheck: 0, document });

function mount(initial = "/") {
  const router = appRouter(initial);
  return { router, ...render(<AppHarness router={router} />) };
}

describe("the inbox", () => {
  test("the sidebar lists every view with its count", async () => {
    const { findByRole } = mount();
    const views = await findByRole("navigation", { name: "Primary" });
    for (const v of VIEWS) {
      const item = within(views).getByRole("link", { name: v.label }).closest("li");
      expect(item?.textContent).toContain(String(PULLS.filter((p) => p.view === v.id).length));
    }
  });

  test("a row says why it is there", async () => {
    const { findByText, getByText } = mount();
    expect(await findByText("fix(temporal): keep renewing the OIDC token after SIGTERM")).toBeTruthy();
    expect(getByText("requested from @acme-platform/runtime 5h ago")).toBeTruthy();
  });

  test("an empty view says so", async () => {
    const { findByText } = mount("/?view=assigned");
    expect(await findByText("Nothing is assigned to you or mentions you.")).toBeTruthy();
  });

  test("j moves the cursor and Enter opens that pull request for review", async () => {
    const { router, findByText } = mount();
    await findByText("Needs my review", { selector: "h1" });
    const u = user();
    await u.keyboard("j");
    await u.keyboard("{Enter}");
    await waitFor(() => expect(router.state.location.pathname).toBe("/review"));
    expect(router.state.location.search).toMatchObject({ view: "needs-review", at: "acme-platform/gateway/418" });
  });

  test("x selects rows and Enter reviews only the selection", async () => {
    const { router, findByText, getByText } = mount();
    await findByText("Needs my review", { selector: "h1" });
    const u = user();
    await u.keyboard("x");
    await u.keyboard("jj");
    await u.keyboard("x");
    expect(getByText("2 selected")).toBeTruthy();
    await u.keyboard("{Enter}");
    await waitFor(() => expect(router.state.location.pathname).toBe("/review"));
    expect(router.state.location.search).toMatchObject({ at: "donaldgifford/boop/52", only: "donaldgifford/boop/52,acme-platform/charts/96" });
  });

  test("] moves to the next view", async () => {
    const { router, findByText } = mount();
    await findByText("Needs my review", { selector: "h1" });
    await user().keyboard("]");
    await waitFor(() => expect(router.state.location.search).toMatchObject({ view: "changed-since" }));
  });
});
