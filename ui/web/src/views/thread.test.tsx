// The DOM must exist before the overlays and user-event load: keep this first.
import { withDOM } from "../../testing/dom";

import { describe, expect, test } from "bun:test";
import { cleanup, render, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";

import type { Schemas } from "../api/client";
import { type FakeApi, fakeApi, type ThreadFixture } from "../../testing/api";
import { AppHarness, appRouter } from "../../testing/app";
import { sentence } from "./thread";

withDOM(cleanup);

const user = () => userEvent.setup({ pointerEventsCheck: 0, document });

function mount(initial: string, api: FakeApi = fakeApi()) {
  const router = appRouter(initial);
  return { router, api, ...render(<AppHarness router={router} api={api} />) };
}

const iso = (minute: number) => new Date(Date.UTC(2026, 2, 1, 12, minute)).toISOString();

// issue is acme-platform/gateway#500: closed as not planned, with a
// comment, a label added, and the close.
const issue: ThreadFixture = {
  thread: {
    repository: { id: 1, owner: "acme-platform", name: "gateway" },
    number: 500,
    kind: "issue",
    title: "The token outlives the worker",
    body: "Seen during a **drain**.",
    bodies_stored: true,
    author: { login: "jun-watanabe", bot: false },
    state: "closed",
    state_reason: "not_planned",
    labels: [{ name: "bug", color: "d73a4a" }],
    assignees: [{ login: "mira-okafor", bot: false }],
    comments: 1,
    created_at: iso(0),
    last_activity_at: iso(30),
    closed_at: iso(30),
    url: "https://github.com/acme-platform/gateway/issues/500",
  },
  entries: [
    { id: "opened", kind: "event", event: "opened", at: iso(0), author: { login: "jun-watanabe", bot: false } },
    { id: "comment-1", kind: "comment", at: iso(10), author: { login: "mira-okafor", bot: false }, body: "It is by design." },
    { id: "event-7-0", kind: "event", event: "labeled", subject: "bug", at: iso(20), author: { login: "mira-okafor", bot: false } },
    { id: "closed", kind: "event", event: "closed", at: iso(30) },
  ],
};

// long is a thread of 150 comments.
const long: ThreadFixture = {
  thread: { ...issue.thread, number: 501, state: "open", title: "A long one" },
  entries: Array.from({ length: 150 }, (_, i): Schemas["Entry"] => ({
    id: `comment-${i + 1}`,
    kind: "comment",
    at: iso(i),
    author: { login: "jun-watanabe", bot: false },
    body: `Comment number ${i + 1}.`,
  })),
};

const threads = { "acme-platform/gateway/500": issue, "acme-platform/gateway/501": long };

describe("the thread page", () => {
  test("an issue: its header, its conversation in order, and no review", async () => {
    const { findByRole, getByRole, getByText } = mount("/t/acme-platform/gateway/500", fakeApi({ threads }));
    const heading = await findByRole("heading", { name: "The token outlives the worker" });
    expect(getByText("closed as not planned")).toBeTruthy();
    expect(getByText("assigned to mira-okafor")).toBeTruthy();
    expect(getByText("drain").tagName).toBe("STRONG");
    expect(getByRole("link", { name: /GitHub/ }).getAttribute("href")).toBe("https://github.com/acme-platform/gateway/issues/500");
    expect(within(heading.closest("header")!).queryByText("Review")).toBeNull();

    const conversation = await findByRole("region", { name: "Conversation" });
    const items = within(conversation).getAllByRole("listitem").map((li) => li.id);
    expect(items).toEqual(["opened", "comment-1", "event-7-0", "closed"]);
    expect(within(conversation).getByText("It is by design.")).toBeTruthy();
    expect(within(conversation).getByText("added the label bug")).toBeTruthy();
    // Closed before lore was listening: no one to name.
    expect(within(conversation).getByText("Closed this")).toBeTruthy();
  });

  test("an open pull request: its review with the line comments, and a way to review it", async () => {
    const { findByRole, getAllByRole } = mount("/t/acme-platform/charts/96");
    const heading = await findByRole("heading", { name: /ServiceMonitor for the API/ });
    expect(within(heading.closest("header")!).getByText("Review").closest("a")?.getAttribute("href")).toContain("/review?");
    const conversation = await findByRole("region", { name: "Conversation" });
    expect(within(conversation).getByText("reviewed")).toBeTruthy();
    const diffLinks = getAllByRole("link", { name: "View in the diff" });
    expect(diffLinks).toHaveLength(3);
    const href = decodeURIComponent(diffLinks[0]!.getAttribute("href") ?? "");
    expect(href).toContain("file=charts/boopd/templates/resourcequota.yaml");
    expect(href).toContain("line=7");
    expect(href).toContain("only=acme-platform/charts/96");
  });

  test("a link to one comment in a long thread opens there, and the rest is a click away", async () => {
    const { api, findByRole } = mount("/t/acme-platform/gateway/501#comment-120", fakeApi({ threads }));
    const conversation = await findByRole("region", { name: "Conversation" });
    await waitFor(() => expect(within(conversation).getAllByRole("listitem")[0]?.id).toBe("comment-120"));
    expect(api.requests).toContain("/api/v1/repos/acme-platform/gateway/threads/501/entries?limit=100&at=comment-120");

    await user().click(within(conversation).getByRole("button", { name: "Show earlier" }));
    await waitFor(() => expect(within(conversation).getAllByRole("listitem")[0]?.id).toBe("comment-20"));
    await user().click(within(conversation).getByRole("button", { name: "Show earlier" }));
    await waitFor(() => expect(within(conversation).getAllByRole("listitem")).toHaveLength(150));
    expect(within(conversation).queryByRole("button", { name: "Show earlier" })).toBeNull();
    expect(within(conversation).queryByRole("button", { name: "Show later" })).toBeNull();
  });

  test("with bodies not kept, it says so and sends the reader to GitHub", async () => {
    const quiet = { "acme-platform/gateway/500": { ...issue, thread: { ...issue.thread, body: "", bodies_stored: false } } };
    const { findByRole, getByRole } = mount("/t/acme-platform/gateway/500", fakeApi({ threads: quiet }));
    expect(await findByRole("note")).toBeTruthy();
    expect(getByRole("link", { name: "Read the conversation on GitHub" }).getAttribute("href")).toBe(issue.thread.url);
  });

  test("a thread that is not there, or not visible, is one answer", async () => {
    const { findByText } = mount("/t/acme-platform/vault/1");
    expect(await findByText("No such thread")).toBeTruthy();
  });

  test("the review screen links to the conversation", async () => {
    const { findByRole } = mount("/review?view=needs-review&at=acme-platform/gateway/418");
    const link = await findByRole("link", { name: "Conversation" });
    expect(link.getAttribute("href")).toBe("/t/acme-platform/gateway/418");
  });

  test("the review screen opens at the file a comment was made on", async () => {
    const { findByRole } = mount("/review?view=needs-review&only=acme-platform/charts/96&at=acme-platform/charts/96&file=charts/boopd/templates/resourcequota.yaml&line=7&side=RIGHT");
    await findByRole("region", { name: "charts/boopd/templates/resourcequota.yaml" });
    const button = await findByRole("button", { name: "charts/boopd/templates/resourcequota.yaml" });
    await waitFor(() => expect(button.getAttribute("aria-current")).toBe("true"));
  });
});

describe("sentence", () => {
  test("says what each event was", () => {
    expect(sentence({ event: "head_changed", subject: "d31467b0000" })).toBe("pushed d31467b");
    expect(sentence({ event: "review_requested", subject: "runtime" })).toBe("asked runtime for a review");
    expect(sentence({ event: "converted_to_draft" })).toBe("marked this a draft");
  });
});
