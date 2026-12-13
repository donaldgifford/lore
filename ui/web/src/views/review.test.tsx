// The DOM must exist before the overlays and user-event load: keep this first.
import { withDOM } from "../../testing/dom";

import { describe, expect, test } from "bun:test";
import { cleanup, render, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";

import { type FakeApi, fakeApi, type FakeApiOptions, fullSha } from "../../testing/api";
import { AppHarness, appRouter } from "../../testing/app";

withDOM(cleanup);

const user = () => userEvent.setup({ pointerEventsCheck: 0, document });

function mount(initial: string, api: FakeApi = fakeApi()) {
  const router = appRouter(initial);
  return { router, api, ...render(<AppHarness router={router} api={api} />) };
}

const gateway = "/review?view=needs-review&at=acme-platform/gateway/418";
const gatewayHead = fullSha("d31467b");
const gatewayDraft = `acme-platform/gateway/418@${gatewayHead}`;
const title = /keep renewing the OIDC token/;

describe("the review screen", () => {
  test("shows the pull request, its head commit and one card per changed file", async () => {
    const { findByRole, getByRole, getByText, getAllByText } = mount(gateway);
    expect(await findByRole("heading", { name: "fix(temporal): keep renewing the OIDC token after SIGTERM" })).toBeTruthy();
    expect(getByText("2 of 4")).toBeTruthy();
    expect(getAllByText("d31467b").length).toBeGreaterThan(0);
    expect(getByText("requested from @acme-platform/runtime 5h ago")).toBeTruthy();
    for (const path of ["CHANGELOG.md", "internal/temporal/oidc.go", "internal/temporal/oidc_test.go"]) {
      expect(await findByRole("region", { name: path })).toBeTruthy();
    }
    expect(getByRole("link", { name: /GitHub/ }).getAttribute("href")).toBe("https://github.com/acme-platform/gateway/pull/418");
  });

  test("the queue is the view as it was when the screen opened", async () => {
    const { router, api, findByRole } = mount(gateway);
    await findByRole("heading", { name: title });
    await user().keyboard("j");
    await waitFor(() => expect(router.state.location.search).toMatchObject({ at: "acme-platform/charts/96" }));
    await findByRole("heading", { name: /ServiceMonitor for the API/ });
    await user().keyboard("k");
    await findByRole("heading", { name: title });
    expect(api.requests.filter((r) => r.startsWith("/api/v1/inbox/needs-review"))).toEqual(["/api/v1/inbox/needs-review?limit=100"]);
  });

  test("an explicit list is the queue, in its order", async () => {
    const only = "acme-platform/charts/96,acme-platform/gateway/418";
    const { api, findByRole, getByText } = mount(`/review?view=needs-review&only=${only}&at=acme-platform/gateway/418`);
    await findByRole("heading", { name: title });
    expect(getByText("2 of 2")).toBeTruthy();
    expect(api.requests.some((r) => r.startsWith("/api/v1/inbox/needs-review"))).toBe(false);
  });

  test("the next pull request's header and diff are asked for ahead of time", async () => {
    const { api, findByRole } = mount(gateway);
    await findByRole("heading", { name: title });
    await waitFor(() => {
      expect(api.requests).toContain("/api/v1/repos/acme-platform/charts/pulls/96");
      expect(api.requests).toContain("/api/v1/repos/acme-platform/charts/pulls/96/diff");
    });
    // Moving on shows what was fetched, and asks for nothing twice.
    await user().keyboard("j");
    await findByRole("heading", { name: /ServiceMonitor for the API/ });
    expect(api.requests.filter((r) => r === "/api/v1/repos/acme-platform/charts/pulls/96/diff")).toHaveLength(1);
  });

  test("v marks the file viewed, and the mark is there after a reload", async () => {
    const first = mount(gateway);
    await first.findByRole("region", { name: "CHANGELOG.md" });
    await user().keyboard("v");
    await waitFor(() => expect(first.getByLabelText("Files viewed").textContent).toContain("1/3"));
    await waitFor(() => expect(first.api.viewed.get(gatewayDraft)).toEqual(new Set(["CHANGELOG.md"])));
    expect(first.api.writes.at(-1)).toEqual({
      path: "/api/v1/repos/acme-platform/gateway/pulls/418/viewed",
      body: { head_sha: gatewayHead, path: "CHANGELOG.md", viewed: true },
    });
    first.unmount();

    const again = mount(gateway, first.api);
    await again.findByRole("region", { name: "CHANGELOG.md" });
    expect(again.getByLabelText("Files viewed").textContent).toContain("1/3");
  });

  test("the summary is saved as it is typed, and is there after a reload", async () => {
    const first = mount(gateway);
    const summary = await first.findByRole("textbox", { name: "Review summary" });
    await user().type(summary, "Looks right to me");
    await waitFor(() => expect(first.api.drafts.get(gatewayDraft)?.body).toBe("Looks right to me"));
    await waitFor(() => expect(first.getByText("Draft saved")).toBeTruthy());
    // A sentence is a request or two, not one a keystroke.
    expect(first.api.writes.length).toBeLessThan(4);
    first.unmount();

    const again = mount(gateway, first.api);
    const restored = (await again.findByRole("textbox", { name: "Review summary" })) as HTMLTextAreaElement;
    expect(restored.value).toBe("Looks right to me");
  });

  test("line comments kept from an earlier session are part of the review", async () => {
    const api = fakeApi();
    api.drafts.set(gatewayDraft, {
      head_sha: gatewayHead,
      body: "",
      comments: [{ id: "c1", path: "internal/temporal/oidc.go", side: "RIGHT", line: 12, body: "Why not the parent context?" }],
    });
    const { findByText } = mount(gateway, api);
    expect(await findByText("1 line comment in this review.")).toBeTruthy();
  });

  test("a draft that cannot be saved says so", async () => {
    const opts: FakeApiOptions = {};
    const api = fakeApi(opts);
    const { findByRole, findByText } = mount(gateway, api);
    const summary = await findByRole("textbox", { name: "Review summary" });
    opts.fail = { status: 503 };
    await user().type(summary, "x");
    expect(await findByText("The draft was not saved")).toBeTruthy();
    opts.fail = undefined;
    await user().click(await findByRole("button", { name: "Retry" }));
    await waitFor(() => expect(api.drafts.get(gatewayDraft)?.body).toBe("x"));
  });

  test("a diff GitHub would not render whole says so, with the way to the rest", async () => {
    const { findByRole, getByText } = mount(gateway, fakeApi({ partial: ["acme-platform/gateway/418"] }));
    const link = await findByRole("link", { name: /See the whole diff on GitHub/ });
    expect(link.getAttribute("href")).toBe("https://github.com/acme-platform/gateway/pull/418/files");
    expect(getByText("This is part of the diff")).toBeTruthy();
    expect(getByText("db/huge.sql")).toBeTruthy();
    expect(getByText(/1 file has no patch/)).toBeTruthy();
  });

  test("nothing is sent to GitHub yet, and the screen says so", async () => {
    const { findByRole, getByText } = mount(gateway);
    const approve = (await findByRole("button", { name: "Approve" })) as HTMLButtonElement;
    expect(approve.disabled).toBe(true);
    expect(getByText(/Nothing here is sent to GitHub yet/)).toBeTruthy();
  });

  test("your own pull request cannot be approved", async () => {
    const { findByRole, getByText, queryByRole } = mount("/review?view=mine-attention&at=donaldgifford/repo-guardian/312");
    await findByRole("heading", { name: /own the clients' default transport/ });
    expect(getByText(/GitHub does not let you approve it/)).toBeTruthy();
    expect(queryByRole("button", { name: "Approve" })).toBeNull();
  });

  test("a pull request that is not there, or not visible, is said to be neither", async () => {
    const { findByText, getByText } = mount("/review?view=needs-review&at=acme-platform/vault/7");
    expect(await findByText("No such pull request")).toBeTruthy();
    expect(getByText(/does not exist, or is in a repository you cannot see/)).toBeTruthy();
    // It opened the screen, so it has a place in the queue.
    expect(getByText("1 of 5")).toBeTruthy();
  });

  test("an empty view has nothing to review", async () => {
    const { findByText } = mount("/review?view=needs-review", fakeApi({ pulls: [] }));
    expect(await findByText("Nothing to review")).toBeTruthy();
  });
});
