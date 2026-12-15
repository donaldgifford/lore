import { useQuery } from "@tanstack/react-query";
import { useMemo, useState } from "react";

import { api, unwrap } from "../api/client";
import { type Narrow, parseNarrow, rowId } from "../api/inbox";
import type { ViewId } from "../views/views";

// maxQueue is the most pull requests a view's queue holds. Nobody walks
// more in one sitting, and the inbox is still there for the rest.
export const maxQueue = 300;

export interface QueueItem {
  // id is owner/repo/number.
  id: string;
  // reason is why the pull request is in the view, when the queue came
  // from one.
  reason: string;
}

async function loadView(view: ViewId, narrow: Narrow): Promise<QueueItem[]> {
  const items: QueueItem[] = [];
  let token: string | undefined;
  do {
    const page = await unwrap(api.GET("/inbox/{view}", { params: { path: { view }, query: { ...parseNarrow(narrow), limit: 100, ...(token ? { page_token: token } : {}) } } }));
    items.push(...page.items.map((row) => ({ id: rowId(row), reason: row.reason })));
    token = page.next_page_token || undefined;
  } while (token && items.length < maxQueue);
  return items.slice(0, maxQueue);
}

// useQueue is what the review screen walks: an explicit list of pull
// requests, or the ones in a view as it was narrowed. Either is resolved once, when the
// screen opens, so the list does not shift under the reader as pull
// requests leave the view.
export function useQueue(view: ViewId, narrow: Narrow, only: string | undefined, at: string | undefined) {
  // Where the screen opened: a pull request the view no longer holds
  // still gets its place, first.
  const [opened] = useState(at);
  const query = useQuery({
    queryKey: ["review", "queue", view, narrow.owner ?? "", narrow.repo ?? "", narrow.author ?? ""],
    queryFn: () => loadView(view, narrow),
    enabled: !only,
    staleTime: Infinity,
    // Dropped as the screen closes: opening it again resolves again.
    gcTime: 0,
    refetchInterval: false,
    refetchOnReconnect: false,
  });
  const items = useMemo<readonly QueueItem[]>(() => {
    const listed = only
      ? only
          .split(",")
          .filter(Boolean)
          .map((id) => ({ id, reason: "" }))
      : (query.data ?? []);
    return opened && !listed.some((item) => item.id === opened) ? [{ id: opened, reason: "" }, ...listed] : listed;
  }, [only, query.data, opened]);
  return { items, isPending: !only && query.isPending, error: only ? null : query.error, retry: () => void query.refetch() };
}
