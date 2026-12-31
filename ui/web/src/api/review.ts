import { type QueryClient, queryOptions, useMutation, useQuery, useQueryClient } from "@tanstack/react-query";

import { api, ProblemError, type Schemas, unwrap } from "./client";

export type Pull = Schemas["Pull"];
export type Diff = Schemas["Diff"];
export type ReviewComment = Schemas["ReviewComment"];
export type Draft = Schemas["Draft"];
export type DraftComment = Schemas["DraftComment"];
export type Side = Schemas["Side"];
export type Sent = Schemas["Sent"];
export type ViewerReview = Schemas["ViewerReview"];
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
  sent: (ref: PullRef) => ["review", "sent", ...at(ref)] as const,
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

const sentState: Record<ReviewEvent, ViewerReview["state"]> = { APPROVE: "approved", REQUEST_CHANGES: "changes_requested", COMMENT: "commented" };

// standing is which of two of a person's reviews stands, as GitHub
// counts them: a verdict before a comment-only review, and then the
// later one.
function standing(a: ViewerReview | undefined, b: ViewerReview | undefined): ViewerReview | undefined {
  if (!a || !b) return a ?? b;
  const verdict = (r: ViewerReview) => r.state !== "commented";
  if (verdict(a) !== verdict(b)) return verdict(a) ? a : b;
  return Date.parse(b.submitted_at) > Date.parse(a.submitted_at) ? b : a;
}

// rememberSent keeps a review GitHub has just taken, for as long as the
// page is open. The API learns of it only when the worker has read the
// pull request again, and until then it would say there is none.
export function rememberSent(client: QueryClient, ref: PullRef, headSha: string, event: ReviewEvent, sent: Sent): void {
  const mine: ViewerReview = { state: sentState[event], commit_sha: headSha, submitted_at: sent.at };
  client.setQueryData<ViewerReview>(reviewKeys.sent(ref), (old) => standing(old, mine));
}

// useViewerReview is the person's own review of a pull request as it
// stands: what the API says, or what was sent from this page when that
// is the one that counts.
export function useViewerReview(ref: PullRef, pull: Pull): ViewerReview | undefined {
  // Only ever written by rememberSent: there is nowhere to fetch it from.
  const sent = useQuery<ViewerReview | null>({ queryKey: reviewKeys.sent(ref), queryFn: () => null, enabled: false, staleTime: Infinity, gcTime: Infinity });
  return standing(pull.viewer_review, sent.data ?? undefined);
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
