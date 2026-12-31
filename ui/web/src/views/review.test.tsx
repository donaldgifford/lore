// The DOM must exist before the overlays and user-event load: keep this first.
import { withDOM } from "../../testing/dom";

import { describe, expect, test } from "bun:test";
import { cleanup, render, waitFor, within } from "@testing-library/react";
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

  test("a twice approves: the first press arms, the second sends, and the inbox follows", async () => {
    const { api, findByRole, findByText, getByRole } = mount(gateway);
    const approve = (await findByRole("button", { name: /^Approve/ })) as HTMLButtonElement;
    expect(approve.disabled).toBe(false);
    const nav = getByRole("navigation", { name: "Primary" });
    // The number beside a view's link in the sidebar.
    const count = (view: string) => within(nav).getByRole("link", { name: view }).closest("li")?.textContent?.replace(view, "");
    await waitFor(() => expect(count("Needs my review")).toBe("4"));

    await user().keyboard("a");
    expect(await findByRole("button", { name: /Press again to approve/ })).toBeTruthy();
    expect(api.reviews).toHaveLength(0);
    await user().keyboard("a");

    expect(await findByText("Approved on GitHub")).toBeTruthy();
    expect(api.reviews).toEqual([{ id: "acme-platform/gateway/418", review: { head_sha: gatewayHead, event: "APPROVE", body: "", comments: [] } }]);
    expect(getByRole("link", { name: /See it on GitHub/ }).getAttribute("href")).toBe("https://github.com/acme-platform/gateway/pull/418#pullrequestreview-9001");
    // No reload: the sidebar reads the inbox again, and the pull request has left the view.
    await waitFor(() => expect(count("Needs my review")).toBe("3"));
    const done = Number(count("Recently done"));
    expect(done).toBeGreaterThan(0);
    // A third press does not send a second review.
    await user().keyboard("a");
    expect(api.reviews).toHaveLength(1);
  });

  // Approve, walk to the next pull request and back: the approval is
  // still there, and it is not made a second time (INV-0003).
  const approveAndReturn = async (api: FakeApi) => {
    const view = mount(gateway, api);
    await view.findByRole("button", { name: /^Approve/ });
    await user().keyboard("a");
    await view.findByRole("button", { name: /Press again to approve/ });
    await user().keyboard("a");
    await view.findByText("Approved on GitHub");
    await user().keyboard("j");
    await view.findByRole("heading", { name: /ServiceMonitor for the API/ });
    await user().keyboard("k");
    await view.findByRole("heading", { name: title });
    return view;
  };

  test("an approval is still shown after going to the next pull request and back", async () => {
    const api = fakeApi();
    const { findByText, getByText, queryByRole } = await approveAndReturn(api);
    expect(await findByText("You approved d31467b")).toBeTruthy();
    expect(getByText("you approved")).toBeTruthy();
    expect(queryByRole("button", { name: /^Approve/ })).toBeNull();
    // The pull request was read again once GitHub had the review.
    const sentAt = api.requests.findIndex((r) => r.endsWith("/pulls/418/reviews"));
    expect(api.requests.slice(sentAt + 1)).toContain("/api/v1/repos/acme-platform/gateway/pulls/418");
    await user().keyboard("a");
    await user().keyboard("a");
    await user().keyboard("r");
    await user().keyboard("r");
    expect(api.reviews).toHaveLength(1);
  });

  test("an approval the worker has not read yet is still shown on the way back", async () => {
    const api = fakeApi({ lag: true });
    const { findByText, queryByRole } = await approveAndReturn(api);
    expect(await findByText("You approved d31467b")).toBeTruthy();
    expect(queryByRole("button", { name: /^Approve/ })).toBeNull();
    await user().keyboard("a");
    await user().keyboard("a");
    expect(api.reviews).toHaveLength(1);
  });

  test("an approval made earlier is shown when the pull request is opened again", async () => {
    const mine = { state: "approved", commit_sha: gatewayHead, submitted_at: new Date().toISOString() } as const;
    const api = fakeApi({ header: { "acme-platform/gateway/418": { viewer_review: mine } } });
    const { findByText, findByRole, getByText, queryByRole } = mount(gateway, api);
    expect(await findByText("You approved d31467b")).toBeTruthy();
    expect(getByText("you approved")).toBeTruthy();
    expect(queryByRole("button", { name: /^Approve/ })).toBeNull();

    // Another review can still be written, and it is not a second approval.
    await user().click(await findByRole("button", { name: "Write another" }));
    const approve = (await findByRole("button", { name: "Approved" })) as HTMLButtonElement;
    expect(approve.disabled).toBe(true);
    expect(((await findByRole("button", { name: /^Request changes/ })) as HTMLButtonElement).disabled).toBe(false);
    await user().keyboard("a");
    await user().keyboard("a");
    expect(api.reviews).toHaveLength(0);
  });

  test("an approval of an earlier commit says so, and the new head can be approved", async () => {
    const mine = { state: "approved", commit_sha: fullSha("ab12cd3"), submitted_at: new Date().toISOString() } as const;
    const api = fakeApi({ header: { "acme-platform/gateway/418": { viewer_review: mine } } });
    const { findByText, findByRole, getByText } = mount(gateway, api);
    expect(await findByText(/The head has moved since/)).toBeTruthy();
    expect(getByText("you approved an earlier commit")).toBeTruthy();
    expect(((await findByRole("button", { name: /^Approve/ })) as HTMLButtonElement).disabled).toBe(false);
    await user().keyboard("a");
    await user().keyboard("a");
    await findByText("Approved on GitHub");
    expect(api.reviews).toHaveLength(1);
  });

  test("a draft started after approving is not hidden behind the approval", async () => {
    const mine = { state: "approved", commit_sha: gatewayHead, submitted_at: new Date().toISOString() } as const;
    const api = fakeApi({ header: { "acme-platform/gateway/418": { viewer_review: mine } } });
    api.drafts.set(gatewayDraft, { head_sha: gatewayHead, body: "One more thing.", comments: [] });
    const { findByRole } = mount(gateway, api);
    const summary = (await findByRole("textbox", { name: "Review summary" })) as HTMLTextAreaElement;
    expect(summary.value).toBe("One more thing.");
    expect(((await findByRole("button", { name: "Approved" })) as HTMLButtonElement).disabled).toBe(true);
  });

  test("one press alone sends nothing, and escape takes it back", async () => {
    const { api, findByRole } = mount(gateway);
    await findByRole("button", { name: /^Approve/ });
    await user().keyboard("a");
    await findByRole("button", { name: /Press again to approve/ });
    await user().keyboard("{Escape}");
    await findByRole("button", { name: /^Approve/ });
    await user().keyboard("r");
    await findByRole("button", { name: /Press again to request changes/ });
    // A different key is a different question, not the answer to the first.
    await user().keyboard("a");
    await findByRole("button", { name: /Press again to approve/ });
    expect(api.reviews).toHaveLength(0);
  });

  test("asking for changes needs a summary, and sends it", async () => {
    const { api, findByRole, findByText } = mount(gateway);
    const summary = (await findByRole("textbox", { name: "Review summary" })) as HTMLTextAreaElement;
    await user().keyboard("rr");
    await waitFor(() => expect(document.activeElement).toBe(summary));
    expect(api.reviews).toHaveLength(0);

    await user().type(summary, "Not yet: see the lease.");
    summary.blur();
    await user().keyboard("rr");
    expect(await findByText("Changes requested on GitHub")).toBeTruthy();
    expect(api.reviews[0]?.review).toMatchObject({ event: "REQUEST_CHANGES", body: "Not yet: see the lease." });
  });

  test("a comment-only review takes the line comments with it, and the draft is gone", async () => {
    const api = fakeApi();
    const line = { id: "c1", path: "internal/temporal/oidc.go", side: "RIGHT" as const, line: 12, body: "Why not the parent context?" };
    api.drafts.set(gatewayDraft, { head_sha: gatewayHead, body: "", comments: [line] });
    const { findByRole, findByText } = mount(gateway, api);
    await findByText("1 line comment in this review.");
    await user().click(await findByRole("button", { name: "Comment only" }));
    expect(await findByText("Review sent to GitHub")).toBeTruthy();
    expect(api.reviews[0]?.review).toEqual({ head_sha: gatewayHead, event: "COMMENT", body: "", comments: [line] });
    expect(api.drafts.has(gatewayDraft)).toBe(false);
    // The panel is ready for another, with nothing left in it.
    await user().click(await findByRole("button", { name: "Write another" }));
    expect(await findByText("No line comments yet.")).toBeTruthy();
    expect(((await findByRole("button", { name: "Comment only" })) as HTMLButtonElement).disabled).toBe(true);
  });

  test("GitHub's refusal is shown in its words, and the draft is kept", async () => {
    const opts: FakeApiOptions = { refuse: { status: 403, code: "github_refused", detail: "Resource protected by organization SAML enforcement." } };
    const api = fakeApi(opts);
    const { findByRole, findByText, getByText } = mount(gateway, api);
    const summary = (await findByRole("textbox", { name: "Review summary" })) as HTMLTextAreaElement;
    await user().type(summary, "Looks right");
    summary.blur();
    await user().keyboard("aa");
    expect(await findByText("GitHub refused the review")).toBeTruthy();
    expect(getByText("GitHub said: Resource protected by organization SAML enforcement.")).toBeTruthy();
    expect(summary.value).toBe("Looks right");
    await waitFor(() => expect(api.drafts.get(gatewayDraft)?.body).toBe("Looks right"));
    // It can be sent again once GitHub would take it.
    opts.refuse = undefined;
    await user().keyboard("aa");
    expect(await findByText("Approved on GitHub")).toBeTruthy();
  });

  test("an approval after the head moved says so, with what changed", async () => {
    const moved = fullSha("beef123");
    const changes = `https://github.com/acme-platform/gateway/pull/418/files/${gatewayHead}..${moved}`;
    const api = fakeApi({ refuse: { status: 409, code: "head_moved", detail: "new commits", head_sha: moved, changes_url: changes } });
    const { findByRole, findByText, getByText } = mount(gateway, api);
    await findByRole("button", { name: /^Approve/ });
    await user().keyboard("aa");
    expect(await findByText("Not approved: the pull request has new commits")).toBeTruthy();
    expect(getByText("beef123")).toBeTruthy();
    expect((await findByRole("link", { name: /See what changed/ })).getAttribute("href")).toBe(changes);
    expect(((await findByRole("button", { name: /^Approve/ })) as HTMLButtonElement).disabled).toBe(true);
    const asked = () => api.requests.filter((r) => r === "/api/v1/repos/acme-platform/gateway/pulls/418").length;
    const before = asked();
    await user().click(await findByRole("button", { name: "Review the new head" }));
    await waitFor(() => expect(asked()).toBe(before + 1));
  });

  test("with actions off the panel offers none, and the draft is still kept", async () => {
    const { findByText, queryByRole, findByRole } = mount(gateway, fakeApi({ header: { "acme-platform/gateway/418": { actions_enabled: false } } }));
    expect(await findByText(/lore is read only here/)).toBeTruthy();
    expect(queryByRole("button", { name: /^Approve/ })).toBeNull();
    expect(queryByRole("button", { name: "Comment only" })).toBeNull();
    expect(await findByRole("textbox", { name: "Review summary" })).toBeTruthy();
  });

  test("someone who cannot push is told what their approval counts for", async () => {
    const { findByText, findByRole } = mount(gateway, fakeApi({ header: { "acme-platform/gateway/418": { viewer_can_push: false } } }));
    expect(await findByText(/does not count it toward the reviews the branch requires/)).toBeTruthy();
    expect(((await findByRole("button", { name: /^Approve/ })) as HTMLButtonElement).disabled).toBe(false);
  });

  test("your own pull request cannot be approved", async () => {
    const { findByRole, getByText, queryByRole } = mount("/review?view=mine-attention&at=donaldgifford/repo-guardian/312");
    await findByRole("heading", { name: /own the clients' default transport/ });
    expect(getByText(/GitHub does not let you approve it/)).toBeTruthy();
    expect(queryByRole("button", { name: /^Approve/ })).toBeNull();
    expect(queryByRole("button", { name: /^Request changes/ })).toBeNull();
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
