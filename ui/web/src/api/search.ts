import { keepPreviousData, useInfiniteQuery } from "@tanstack/react-query";

import { maxQueue } from "../review/queue";
import { api, type Schemas, unwrap } from "./client";
import { rowId } from "./inbox";

export type SearchResult = Schemas["SearchResult"];
export type ThreadHit = Schemas["ThreadHit"];
export type CommentHit = Schemas["CommentHit"];
export type Segment = Schemas["Segment"];

export type SearchIn = "threads" | "comments";
export type SearchSort = "relevance" | "updated" | "created";

// PageSearch is the search page's URL, and the only state it has: the
// query, the tab and the order.
export interface PageSearch {
  q: string;
  in: SearchIn;
  sort: SearchSort;
}

// maxQueryBytes is the API's cap on a query.
export const maxQueryBytes = 512;

// maxHits is the most the API pages through; past it, narrow the search.
export const maxHits = 1000;

const searchIns: readonly SearchIn[] = ["threads", "comments"];
const searchSorts: readonly SearchSort[] = ["relevance", "updated", "created"];

// parseSearchPage reads the search page's URL. What it does not know is
// the default.
export function parseSearchPage(search: Record<string, unknown>): PageSearch {
  const pick = <T extends string>(v: unknown, from: readonly T[]): T | undefined => from.find((x) => x === v);
  return {
    // The router reads a query of digits as a number.
    q: typeof search.q === "string" ? search.q : typeof search.q === "number" ? String(search.q) : "",
    in: pick(search.in, searchIns) ?? "threads",
    sort: pick(search.sort, searchSorts) ?? "relevance",
  };
}

// searchParams is the URL's search of a PageSearch, without the
// defaults, so the plain link is the short one.
export function searchParams(s: PageSearch): Partial<PageSearch> {
  return { ...(s.q ? { q: s.q } : {}), ...(s.in === "threads" ? {} : { in: s.in }), ...(s.sort === "relevance" ? {} : { sort: s.sort }) };
}

// validatePageSearch is the route's reading of its URL: what parseSearchPage
// reads, without the defaults, so every link to the page may leave them
// out.
export function validatePageSearch(search: Record<string, unknown>): Partial<PageSearch> {
  return searchParams(parseSearchPage(search));
}

export const searchKeys = {
  all: ["search"] as const,
  page: (s: PageSearch) => ["search", s.q.trim(), s.in, s.sort] as const,
};

// useSearchResults is a search's results, a page at a time. The page on
// screen stays while the next search loads, and a search that another
// overtook is cancelled: its signal goes with the request.
export function useSearchResults(s: PageSearch) {
  const q = s.q.trim();
  return useInfiniteQuery({
    queryKey: searchKeys.page(s),
    queryFn: ({ pageParam, signal }) =>
      unwrap(api.GET("/search", { params: { query: { q, in: s.in, sort: s.sort, ...(pageParam ? { page_token: pageParam } : {}) } }, signal })),
    initialPageParam: "",
    getNextPageParam: (last) => last.next_page_token || undefined,
    enabled: q !== "",
    placeholderData: keepPreviousData,
    refetchInterval: false,
  });
}

// openPulls is the ids of the open pull requests among hits.
export function openPulls(hits: readonly ThreadHit[]): string[] {
  return hits.filter((h) => h.kind === "pull" && h.state === "open").map(rowId);
}

// loadSearchQueue is the open pull requests a search finds, in its
// order, up to a review queue's limit.
export async function loadSearchQueue(s: PageSearch): Promise<string[]> {
  const ids: string[] = [];
  let token: string | undefined;
  do {
    const page = await unwrap(api.GET("/search", { params: { query: { q: s.q.trim(), in: "threads", sort: s.sort, limit: 50, ...(token ? { page_token: token } : {}) } } }));
    ids.push(...openPulls(page.threads ?? []));
    token = page.next_page_token || undefined;
  } while (token && ids.length < maxQueue);
  return ids.slice(0, maxQueue);
}
