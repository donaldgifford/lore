import { useInfiniteQuery, useQuery } from "@tanstack/react-query";

import type { ViewId } from "../views/views";
import { api, type Schemas, unwrap } from "./client";

export type InboxRow = Schemas["InboxRow"];
export type InboxRepository = Schemas["InboxRepository"];

// AuthorKind is who opened a pull request: a person, or a bot such as
// Dependabot or Renovate.
export type AuthorKind = "people" | "bots";

// listPollMs is how often a list asks again, the interval boop uses for
// its lists.
export const listPollMs = 30_000;

// Narrow limits the inbox to an account's repositories, to one of them,
// and to what people or bots opened. It lives in the URL, on the inbox
// and on the review screen walking it.
export interface Narrow {
  owner?: string | undefined;
  repo?: string | undefined;
  author?: AuthorKind | undefined;
}

// parseNarrow reads the narrowing from a URL's search parameters, with
// no key for what is not narrowed. A repository name without its account
// is not a narrowing anyone can make here.
export function parseNarrow(search: { owner?: unknown; repo?: unknown; author?: unknown }): { owner?: string; repo?: string; author?: AuthorKind } {
  const text = (v: unknown) => (typeof v === "string" && v !== "" ? v : undefined);
  const owner = text(search.owner);
  const repo = owner ? text(search.repo) : undefined;
  const author = search.author === "people" || search.author === "bots" ? search.author : undefined;
  return { ...(owner ? { owner } : {}), ...(repo ? { repo } : {}), ...(author ? { author } : {}) };
}

export const inboxKeys = {
  all: ["inbox"] as const,
  counts: (n: Narrow) => ["inbox", "counts", n.owner ?? "", n.repo ?? "", n.author ?? ""] as const,
  view: (view: ViewId, n: Narrow) => ["inbox", "view", view, n.owner ?? "", n.repo ?? "", n.author ?? ""] as const,
  repositories: (view: ViewId) => ["inbox", "repositories", view] as const,
};

// rowId is a pull request's id in a URL: owner/repo/number.
export function rowId(row: Pick<InboxRow, "repository" | "number">): string {
  return `${row.repository.owner}/${row.repository.name}/${row.number}`;
}

// useInboxCounts is every view's size in one call, for the sidebar.
export function useInboxCounts(narrow: Narrow) {
  return useQuery({
    queryKey: inboxKeys.counts(narrow),
    queryFn: async () => {
      const inbox = await unwrap(api.GET("/inbox", { params: { query: parseNarrow(narrow) } }));
      return new Map(inbox.views.map((v) => [v.id, v.count]));
    },
    refetchInterval: listPollMs,
  });
}

// useInboxView is a view's rows, a page at a time.
export function useInboxView(view: ViewId, narrow: Narrow) {
  return useInfiniteQuery({
    queryKey: inboxKeys.view(view, narrow),
    queryFn: ({ pageParam }) =>
      unwrap(
        api.GET("/inbox/{view}", {
          params: { path: { view }, query: { ...parseNarrow(narrow), ...(pageParam ? { page_token: pageParam } : {}) } },
        }),
      ),
    initialPageParam: "",
    getNextPageParam: (last) => last.next_page_token || undefined,
    refetchInterval: listPollMs,
  });
}

// useViewRepositories is the repositories a view holds pull requests of,
// with how many people and bots opened: what the filters offer. It does
// not depend on the narrowing, so changing a filter asks for nothing.
export function useViewRepositories(view: ViewId) {
  return useQuery({
    queryKey: inboxKeys.repositories(view),
    queryFn: async () => (await unwrap(api.GET("/inbox/{view}/repositories", { params: { path: { view } } }))).items,
    refetchInterval: listPollMs,
  });
}
