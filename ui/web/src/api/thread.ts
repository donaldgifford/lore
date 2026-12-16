import { type InfiniteData, infiniteQueryOptions, queryOptions, useInfiniteQuery, useQuery } from "@tanstack/react-query";

import { api, type Schemas, unwrap } from "./client";
import type { PullRef } from "./review";

export type Thread = Schemas["Thread"];
export type Entry = Schemas["Entry"];
export type EntryPage = Schemas["EntryPage"];

// ThreadRef names an issue or a pull request the way GitHub's URLs do.
export type ThreadRef = PullRef;

// The most entries a page asks for: the API's own limit, so that a long
// thread is few requests.
export const entryPageSize = 100;

const at = (ref: ThreadRef) => [ref.owner.toLowerCase(), ref.repo.toLowerCase(), ref.number] as const;

export const threadKeys = {
  thread: (ref: ThreadRef) => ["thread", "header", ...at(ref)] as const,
  entries: (ref: ThreadRef, anchor: string | undefined) => ["thread", "entries", ...at(ref), anchor ?? ""] as const,
};

export const threadQuery = (ref: ThreadRef) =>
  queryOptions({
    queryKey: threadKeys.thread(ref),
    queryFn: () => unwrap(api.GET("/repos/{owner}/{repo}/threads/{number}", { params: { path: ref } })),
  });

// A page is asked for by a token an earlier page gave, or, for the first,
// by the entry a link names.
type PageParam = { token: string } | { at: string | undefined };

export const entriesQuery = (ref: ThreadRef, anchor: string | undefined) =>
  infiniteQueryOptions({
    queryKey: threadKeys.entries(ref, anchor),
    initialPageParam: { at: anchor } as PageParam,
    queryFn: ({ pageParam }) => {
      const query = "token" in pageParam ? { page_token: pageParam.token, limit: entryPageSize } : { limit: entryPageSize, ...(pageParam.at ? { at: pageParam.at } : {}) };
      return unwrap(api.GET("/repos/{owner}/{repo}/threads/{number}/entries", { params: { path: ref, query } }));
    },
    getNextPageParam: (last: EntryPage): PageParam | undefined => (last.next_page_token ? { token: last.next_page_token } : undefined),
    getPreviousPageParam: (first: EntryPage): PageParam | undefined => (first.previous_page_token ? { token: first.previous_page_token } : undefined),
  });

export const useThread = (ref: ThreadRef) => useQuery(threadQuery(ref));
export const useEntries = (ref: ThreadRef, anchor: string | undefined) => useInfiniteQuery(entriesQuery(ref, anchor));

// entriesOf is every entry read so far, oldest first.
export const entriesOf = (data: InfiniteData<EntryPage> | undefined): Entry[] => data?.pages.flatMap((p) => p.items) ?? [];
