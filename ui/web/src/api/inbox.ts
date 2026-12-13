import { useInfiniteQuery, useQuery } from "@tanstack/react-query";

import type { ViewId } from "../views/views";
import { api, type Schemas, unwrap } from "./client";

export type InboxRow = Schemas["InboxRow"];

// listPollMs is how often a list asks again, the interval boop uses for
// its lists.
export const listPollMs = 30_000;

// Narrow limits the inbox to an account's repositories, and to one of
// them. It lives in the URL.
export interface Narrow {
  owner?: string | undefined;
  repo?: string | undefined;
}

const narrowQuery = (n: Narrow) => ({ ...(n.owner ? { owner: n.owner } : {}), ...(n.repo ? { repo: n.repo } : {}) });

export const inboxKeys = {
  all: ["inbox"] as const,
  counts: (n: Narrow) => ["inbox", "counts", n.owner ?? "", n.repo ?? ""] as const,
  view: (view: ViewId, n: Narrow) => ["inbox", "view", view, n.owner ?? "", n.repo ?? ""] as const,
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
      const inbox = await unwrap(api.GET("/inbox", { params: { query: narrowQuery(narrow) } }));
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
          params: { path: { view }, query: { ...narrowQuery(narrow), ...(pageParam ? { page_token: pageParam } : {}) } },
        }),
      ),
    initialPageParam: "",
    getNextPageParam: (last) => last.next_page_token || undefined,
    refetchInterval: listPollMs,
  });
}
