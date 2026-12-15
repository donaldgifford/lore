// The DOM must exist before the overlays and user-event load: keep this first.
import { withDOM } from "../../testing/dom";

import { describe, expect, test } from "bun:test";
import { cleanup, render, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";

import { fakeApi, type FakeApiOptions, toThreadHit } from "../../testing/api";
import { AppHarness, appRouter } from "../../testing/app";
import { PULLS } from "../../testing/fixtures";
import { botsOf, hasTerm, toggleTerm, withBots, words } from "../search/query";

withDOM(cleanup);

const user = () => userEvent.setup({ pointerEventsCheck: 0, document });

function mount(initial = "/search", opts: FakeApiOptions = {}) {
  const router = appRouter(initial);
  const api = fakeApi(opts);
  return { router, api, opts, ...render(<AppHarness router={router} api={api} />) };
}

const box = (getByRole: (role: string, o: { name: string }) => HTMLElement) => getByRole("searchbox", { name: "Search" }) as HTMLInputElement;
// linkText finds a link by all its text: a title's match is marked, and
// happy-dom leaves a mark out of the link's name.
const linkText = (text: string) => (_: string, el: Element | null) => el?.tagName === "A" && el.textContent === text;
const pull = (i: number) => PULLS[i] as (typeof PULLS)[number];

describe("the query's text", () => {
  test("splits as the API does, quotes and all", () => {
    expect(words(' label:"good first issue"  retry ')).toEqual(['label:"good first issue"', "retry"]);
  });

  test("a facet goes in and comes out again", () => {
    const q = toggleTerm("retry", "repo:acme/api");
    expect(q).toBe("retry repo:acme/api");
    expect(hasTerm(q, "REPO:acme/api")).toBe(true);
    expect(toggleTerm(q, "repo:acme/api")).toBe("retry");
  });

  test("People and Bots write -is:bot and is:bot, and All neither", () => {
    expect(withBots("retry is:bot", "people")).toBe("retry -is:bot");
    expect(botsOf("retry -is:bot")).toBe("people");
    expect(withBots("retry -is:bot", "all")).toBe("retry");
  });
});

describe("the search page", () => {
  test("from the inbox to a comment, with no mouse", async () => {
    const { router, findByRole, findByText, getByRole } = mount("/");
    expect(await findByRole("button", { name: "Search" })).toBeTruthy();
    const u = user();
    await u.keyboard("{Control>}k{/Control}");
    await waitFor(() => expect(router.state.location.pathname).toBe("/search"));
    await waitFor(() => expect(document.activeElement).toBe(box(getByRole)));

    await u.keyboard("maxSurge{Enter}");
    await waitFor(() => expect(router.state.location.search).toEqual({ q: "maxSurge" }));
    expect(document.activeElement).not.toBe(box(getByRole));
    await u.keyboard("]");
    expect(await findByText("Is one surge pod right when", { exact: false })).toBeTruthy();
    expect(router.state.location.search).toEqual({ q: "maxSurge", in: "comments" });

    await u.keyboard("{Enter}");
    await waitFor(() => expect(router.state.location.pathname).toBe(`/t/${pull(2).owner}/${pull(2).repo}/${pull(2).number}`));
    expect(router.state.location.hash).toBe("review-1");
  });

  test("/ opens it, and on the page puts the cursor back in the box", async () => {
    const { router, findByRole, getByRole } = mount("/search?q=token");
    await findByRole("tab", { name: /Issues and pull requests/ });
    expect(document.activeElement).not.toBe(box(getByRole));
    await user().keyboard("/");
    expect(document.activeElement).toBe(box(getByRole));
    expect(router.state.location.search).toEqual({ q: "token" });
  });

  test("the link is the search: query, tab and order", async () => {
    const { findByText, getByRole } = mount("/search?q=percentage&in=comments&sort=updated");
    expect(await findByText("Is one surge pod right when", { exact: false })).toBeTruthy();
    expect(box(getByRole).value).toBe("percentage");
    expect(getByRole("tab", { name: /Comments/ }).getAttribute("aria-selected")).toBe("true");
    expect(getByRole("combobox", { name: "Order" }).textContent).toContain("Recently updated");
  });

  test("each tab has its total", async () => {
    const { findByRole, getByRole } = mount("/search?q=token");
    const threads = await findByRole("tab", { name: /Issues and pull requests/ });
    await waitFor(() => expect(threads.textContent).toContain("2"));
    expect(getByRole("tab", { name: /Comments/ }).textContent).toContain("0");
  });

  test("a facet edits the query, and the box says so", async () => {
    const { router, findByRole, getByRole } = mount("/search?q=fix");
    const facets = await findByRole("complementary", { name: "Narrow the search" });
    const repo = `${pull(1).owner}/${pull(1).repo}`;
    await user().click(within(facets).getByRole("button", { name: new RegExp(`^${repo}`) }));
    await waitFor(() => expect(router.state.location.search).toEqual({ q: `fix repo:${repo}` }));
    expect(box(getByRole).value).toBe(`fix repo:${repo}`);
    expect(within(facets).getByRole("button", { name: new RegExp(`^${repo}`) }).getAttribute("aria-pressed")).toBe("true");

    await user().click(within(facets).getByRole("tab", { name: /^People/ }));
    await waitFor(() => expect(router.state.location.search).toEqual({ q: `fix repo:${repo} -is:bot` }));
  });

  test("x selects, and Enter reviews the selected open pull requests, then comes back", async () => {
    const { router, findByText } = mount("/search?q=fix");
    expect(await findByText(linkText(pull(1).title))).toBeTruthy();
    const u = user();
    await u.keyboard("xjx{Enter}");
    await waitFor(() => expect(router.state.location.pathname).toBe("/review"));
    const search = router.state.location.search as { only?: string; back?: string };
    expect(search.only?.split(",")).toHaveLength(2);
    expect(search.back).toBe("/search?q=fix");

    // The review screen loads when it is opened; its way back is the search.
    await u.click(await findByText(linkText("Search"), {}, { timeout: 5000 }));
    await waitFor(() => expect(router.state.location.pathname).toBe("/search"));
    expect(router.state.location.search).toEqual({ q: "fix" });
  });

  test("before anything is typed it shows what a search can say", async () => {
    const { findByText, getByRole, router } = mount("/search");
    expect(await findByText("path:charts/lore is:merged")).toBeTruthy();
    await user().click(getByRole("button", { name: "author:@me is:open" }));
    await waitFor(() => expect(router.state.location.search).toEqual({ q: "author:@me is:open" }));
  });

  test("no results says so", async () => {
    const { findByText } = mount("/search?q=nothing-matches-this");
    expect(await findByText("Nothing found")).toBeTruthy();
  });

  test("a query the API would not read says why", async () => {
    const { findByText } = mount("/search?q=is:wip", { search: { refuse: { status: 400, code: "bad_request", detail: 'is: takes pr, issue, open, closed, merged, draft or bot, not "wip"' } } });
    expect(await findByText("lore could not read that search")).toBeTruthy();
    expect(await findByText(/not "wip"/)).toBeTruthy();
  });

  test("search away says so, and tries again", async () => {
    const { findByText, findByRole, opts } = mount("/search?q=fix", { search: { refuse: { status: 503, code: "search_unavailable" } } });
    expect(await findByText("Search is unavailable")).toBeTruthy();
    delete opts.search?.refuse;
    await user().click(await findByRole("button", { name: "Try again" }));
    expect(await findByText(linkText(pull(1).title))).toBeTruthy();
  });

  test("past 1,000 results it says to narrow", async () => {
    const { findByRole } = mount("/search?q=fix", { search: { threadsTotal: 4321 } });
    expect((await findByRole("note")).textContent).toContain("4,321 found");
  });

  test("without search there is no trigger, and the page says it is off", async () => {
    const { findByText, queryByRole } = mount("/search?q=fix", { search: { off: true } });
    expect(await findByText("Search is off")).toBeTruthy();
    expect(queryByRole("button", { name: "Search" })).toBeNull();
  });

  test("a snippet holding markup shows it as text", async () => {
    const hit = { ...toThreadHit(pull(1)), snippet: [{ text: '<img src=x onerror="alert(1)">', mark: true }, { text: " <b>bold</b>", mark: false }] };
    const { findByText, container } = mount("/search?q=img", { search: { threads: [hit] } });
    expect(await findByText('<img src=x onerror="alert(1)">')).toBeTruthy();
    expect(container.querySelector("img")).toBeNull();
    expect(container.querySelector("b")).toBeNull();
  });

  test("an issue is drawn without a pull request's checks and size", async () => {
    const issue = { ...toThreadHit(pull(1)), kind: "issue" as const, title: "An issue about tokens", checks: "failing" as const };
    const { findByText, queryByText } = mount("/search?q=tokens", { search: { threads: [issue] } });
    expect(await findByText("issue")).toBeTruthy();
    expect(queryByText("checks failing")).toBeNull();
    expect(queryByText(/files$/)).toBeNull();
  });
});
