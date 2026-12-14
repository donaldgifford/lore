import { queryOptions, useMutation, useQuery, useQueryClient } from "@tanstack/react-query";

import { api, ProblemError, type Schemas, unwrap } from "./client";

export type Pull = Schemas["Pull"];
export type Diff = Schemas["Diff"];
export type ReviewComment = Schemas["ReviewComment"];
export type Draft = Schemas["Draft"];
export type DraftComment = Schemas["DraftComment"];
export type Side = Schemas["Side"];
export type Sent = Schemas["Sent"];
export type ReviewEvent = Schemas["ReviewInput"]["event"];

// PullRef names a pull request the way GitHub's URLs do.
export interface PullRef {
  owner: string;
  repo: string;
  number: number;
}

// parseRef reads a pull request's id in a URL: owner/repo/number.
export function parseRef(id: string | undefined): PullRef | undefined {
  const [owner, repo, number, ...rest] = (id ?? "").split("/");
  const n = Number(number);
  if (!owner || !repo || rest.length > 0 || !Number.isInteger(n) || n < 1) return undefined;
  return { owner, repo, number: n };
}

// diffStaleMs is how long a fetched diff is shown without asking again:
// what the API itself keeps one for. A new head is a new query.
const diffStaleMs = 5 * 60_000;

const at = (ref: PullRef) => [ref.owner.toLowerCase(), ref.repo.toLowerCase(), ref.number] as const;

export const reviewKeys = {
  pull: (ref: PullRef) => ["review", "pull", ...at(ref)] as const,
  diff: (ref: PullRef, headSha: string) => ["review", "diff", ...at(ref), headSha] as const,
  comments: (ref: PullRef) => ["review", "comments", ...at(ref)] as const,
  draft: (ref: PullRef, headSha: string) => ["review", "draft", ...at(ref), headSha] as const,
};

export const pullQuery = (ref: PullRef) =>
  queryOptions({
    queryKey: reviewKeys.pull(ref),
    queryFn: () => unwrap(api.GET("/repos/{owner}/{repo}/pulls/{number}", { params: { path: ref } })),
  });

export const diffQuery = (ref: PullRef, headSha: string) =>
  queryOptions({
    queryKey: reviewKeys.diff(ref, headSha),
    queryFn: () => unwrap(api.GET("/repos/{owner}/{repo}/pulls/{number}/diff", { params: { path: ref } })),
    staleTime: diffStaleMs,
  });

export const commentsQuery = (ref: PullRef) =>
  queryOptions({
    queryKey: reviewKeys.comments(ref),
    queryFn: async () => (await unwrap(api.GET("/repos/{owner}/{repo}/pulls/{number}/comments", { params: { path: ref } }))).items,
  });

// The draft is read once and then kept by the screen, which writes every
// change back to the cache: asking again would only race the saves.
export const draftQuery = (ref: PullRef, headSha: string) =>
  queryOptions({
    queryKey: reviewKeys.draft(ref, headSha),
    queryFn: () => unwrap(api.GET("/repos/{owner}/{repo}/pulls/{number}/draft", { params: { path: ref, query: { head_sha: headSha } } })),
    staleTime: Infinity,
  });

export const usePull = (ref: PullRef) => useQuery(pullQuery(ref));
export const useDiff = (ref: PullRef, headSha: string) => useQuery(diffQuery(ref, headSha));
export const useReviewComments = (ref: PullRef) => useQuery(commentsQuery(ref));
export const useDraft = (ref: PullRef, headSha: string) => useQuery(draftQuery(ref, headSha));

// usePrefetchPull asks for a pull request's header, diff and comments
// before they are needed, so the next one in a queue opens without a
// visible load.
export function usePrefetchPull(): (ref: PullRef) => void {
  const client = useQueryClient();
  return (ref) => {
    void client.prefetchQuery(commentsQuery(ref));
    void client
      .fetchQuery(pullQuery(ref))
      .then((pull) => client.prefetchQuery(diffQuery(ref, pull.head_sha)))
      // A prefetch that fails says nothing: the screen asks again and shows it.
      .catch(() => undefined);
  };
}

export interface DraftInput {
  body: string;
  comments: DraftComment[];
}

// saveDraft replaces the draft review of one head commit.
export function saveDraft(ref: PullRef, headSha: string, draft: DraftInput): Promise<Draft> {
  return unwrap(api.PUT("/repos/{owner}/{repo}/pulls/{number}/draft", { params: { path: ref }, body: { head_sha: headSha, ...draft } }));
}

// useSetViewed marks a file viewed, or not, and answers with the files
// that now are.
export function useSetViewed(ref: PullRef, headSha: string) {
  return useMutation({
    mutationFn: (v: { path: string; viewed: boolean }) =>
      unwrap(api.PUT("/repos/{owner}/{repo}/pulls/{number}/viewed", { params: { path: ref }, body: { head_sha: headSha, ...v } })),
  });
}

// submitReview sends one review to GitHub as the person signed in: the
// event, the summary and the line comments, on the head commit they
// were shown.
export function submitReview(ref: PullRef, headSha: string, event: ReviewEvent, draft: DraftInput): Promise<Sent> {
  return unwrap(api.POST("/repos/{owner}/{repo}/pulls/{number}/reviews", { params: { path: ref }, body: { head_sha: headSha, event, ...draft } }));
}

// HeadMoved is what the API says when an approval was refused because
// the pull request has commits the person was not shown.
export interface HeadMoved {
  headSha: string;
  changesUrl: string | undefined;
}

export function headMoved(error: unknown): HeadMoved | undefined {
  if (!(error instanceof ProblemError) || error.reason !== "head_moved") return undefined;
  const headSha = error.text("head_sha");
  return headSha ? { headSha, changesUrl: error.text("changes_url") } : undefined;
}
