// The DOM must exist before the overlays and user-event load: keep this first.
import { withDOM } from "../../testing/dom";

import { describe, expect, test } from "bun:test";
import { cleanup, render, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";

import { AppHarness, appRouter } from "../../testing/app";
import { fakeApi, type FakeApiOptions } from "../../testing/api";
import { PULLS } from "../../testing/fixtures";
import { VIEWS } from "./views";

withDOM(cleanup);

const user = () => userEvent.setup({ pointerEventsCheck: 0, document });

function mount(initial = "/", opts: FakeApiOptions = {}) {
  const router = appRouter(initial);
  const api = fakeApi(opts);
  return { router, api, opts, ...render(<AppHarness router={router} api={api} />) };
}

describe("the inbox", () => {
  test("the sidebar lists every view with its count", async () => {
    const { findByRole } = mount();
    const views = await findByRole("navigation", { name: "Primary" });
    expect(VIEWS).toHaveLength(7);
    for (const v of VIEWS) {
      const want = String(PULLS.filter((p) => p.view === v.id).length);
      await waitFor(() => expect(within(views).getByRole("link", { name: v.label }).closest("li")?.textContent).toContain(want));
    }
  });

  test("a row says why it is there", async () => {
    const { findByText, getByText } = mount();
    expect(await findByText("fix(temporal): keep renewing the OIDC token after SIGTERM")).toBeTruthy();
    expect(getByText("requested from @acme-platform/runtime 5h ago")).toBeTruthy();
  });

  test("an empty view says so", async () => {
    const { findByText } = mount("/?view=mine-drafts", { pulls: [] });
    expect(await findByText("You have no open drafts.")).toBeTruthy();
  });

  test("a view that is no longer there is the first one", async () => {
    const { findByText } = mount("/?view=assigned");
    expect(await findByText("Needs my review", { selector: "h1" })).toBeTruthy();
  });

  test("rows wait for the API, with a loading state and no count", async () => {
    const { findByRole, findByText, queryByText } = mount();
    expect(await findByRole("status", { name: "Loading" })).toBeTruthy();
    expect(queryByText("Nothing here")).toBeNull();
    expect(await findByText("fix(temporal): keep renewing the OIDC token after SIGTERM")).toBeTruthy();
  });

  test("a failure says what failed and retries", async () => {
    const { findByRole, findByText, opts } = mount("/", { fail: { status: 503 } });
    const alert = await findByRole("alert");
    expect(alert.textContent).toContain("unavailable");
    delete opts.fail;
    await user().click(within(alert).getByRole("button"));
    expect(await findByText("fix(temporal): keep renewing the OIDC token after SIGTERM")).toBeTruthy();
  });

  test("a long view loads a page at a time", async () => {
    const many = Array.from({ length: 60 }, (_, i) => ({ ...(PULLS[0] as (typeof PULLS)[number]), number: 1000 + i, id: `o/r/${1000 + i}`, title: `Change ${i}`, view: "needs-review" as const }));
    const { findByText, findByRole, queryByText, api } = mount("/", { pulls: many });
    expect(await findByText("Change 0")).toBeTruthy();
    expect(queryByText("Change 55")).toBeNull();
    await user().click(await findByRole("button", { name: "Load more" }));
    expect(await findByText("Change 55")).toBeTruthy();
    expect(api.requests.some((r) => r.includes("page_token=50"))).toBe(true);
  });

  test("a repository's name narrows the inbox, in the URL, and the counts follow", async () => {
    const { router, api, findByRole, findAllByRole } = mount();
    const u = user();
    await u.click((await findAllByRole("link", { name: "Only acme-platform/gateway" }))[0] as HTMLElement);
    await waitFor(() => expect(router.state.location.search).toMatchObject({ view: "needs-review", owner: "acme-platform", repo: "gateway" }));
    await waitFor(() => expect(api.requests).toContain("/api/v1/inbox/needs-review?owner=acme-platform&repo=gateway"));
    await waitFor(() => expect(api.requests).toContain("/api/v1/inbox?owner=acme-platform&repo=gateway"));
    // Changing view keeps the narrowing; the chip clears it.
    await u.keyboard("]");
    await waitFor(() => expect(router.state.location.search).toMatchObject({ view: "changed-since", owner: "acme-platform", repo: "gateway" }));
    await u.click(await findByRole("link", { name: /Show every repository/ }));
    await waitFor(() => expect(router.state.location.search).toEqual({ view: "changed-since" }));
  });

  test("bots can be left out: the rows, the counts and the review queue follow", async () => {
    const { router, api, findByRole, findByText, queryByText } = mount();
    const u = user();
    const bot = "build(deps): Bump github.com/go-jose/go-jose/v4 from 4.1.4 to 4.1.6";
    await findByRole("tab", { name: /^People ?3$/ });
    expect(await findByText(bot)).toBeTruthy();
    await u.click(await findByRole("tab", { name: /^People/ }));
    await waitFor(() => expect(router.state.location.search).toEqual({ view: "needs-review", author: "people" }));
    await waitFor(() => expect(queryByText(bot)).toBeNull());
    expect(api.requests).toContain("/api/v1/inbox?author=people");

    await u.click(await findByText("fix(temporal): keep renewing the OIDC token after SIGTERM"));
    await waitFor(() => expect(router.state.location.pathname).toBe("/review"));
    expect(router.state.location.search).toMatchObject({ author: "people", at: "acme-platform/gateway/418" });
    expect(await findByText(/of 3$/)).toBeTruthy();
    expect(api.requests).toContain("/api/v1/inbox/needs-review?author=people&limit=100");
    // The way back is the inbox as it was narrowed.
    await u.click(await findByRole("button", { name: "Needs my review" }));
    await waitFor(() => expect(router.state.location.search).toEqual({ view: "needs-review", author: "people" }));
  });

  test("the repository picker offers what the author filter leaves, and narrows to one", async () => {
    const { router, findByRole, findAllByRole } = mount("/?view=needs-review&author=bots");
    const u = user();
    await findByRole("tab", { name: /^Bots ?1$/ });
    await u.click(await findByRole("combobox", { name: "Repository" }));
    const options = await findAllByRole("option");
    expect(options.map((o) => o.textContent)).toEqual(["Every repository", "donaldgifford/boop1"]);
    await u.click(options[1] as HTMLElement);
    await waitFor(() => expect(router.state.location.search).toEqual({ view: "needs-review", owner: "donaldgifford", repo: "boop", author: "bots" }));
    // The keys still walk the list, not the picker.
    await u.keyboard("]");
    await waitFor(() => expect(router.state.location.search).toMatchObject({ view: "changed-since", repo: "boop", author: "bots" }));
  });

  test("an author the inbox does not know is no narrowing", async () => {
    const { api, findByRole } = mount("/?view=needs-review&author=robots");
    expect((await findByRole("tab", { name: /^All/ })).getAttribute("aria-selected")).toBe("true");
    expect(api.requests).toContain("/api/v1/inbox/needs-review");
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
