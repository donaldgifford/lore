import { EmptyState } from "@donaldgifford/design-system/blocks/empty-state";
import { Time } from "@donaldgifford/design-system/blocks/time";
import { Badge } from "@donaldgifford/design-system/components/badge";
import { Button } from "@donaldgifford/design-system/components/button";
import { Skeleton } from "@donaldgifford/design-system/components/skeleton";
import { isApiError } from "@donaldgifford/design-system/lib/errors";
import { cn } from "@donaldgifford/design-system/lib/utils";
import { RouteErrorLayout } from "@donaldgifford/design-system/shell/route-error";
import { IconAlertTriangle, IconExternalLink, IconLink } from "@tabler/icons-react";
import { Link, useLocation, useParams } from "@tanstack/react-router";
import { useEffect, useMemo, useRef, useState } from "react";

import type { ReviewComment } from "../api/review";
import { type Entry, entriesOf, type Thread, type ThreadRef, useEntries, useThread } from "../api/thread";
import { Markdown } from "../components/markdown";
import { DEFAULT_VIEW } from "./views";

// ThreadView is one issue or pull request and its conversation, oldest
// first, read only: replying stays on GitHub. A link with #<entry> opens
// at that entry, however long the thread.
export function ThreadView() {
  const { owner, repo, number } = useParams({ from: "/shell/t/$owner/$repo/$number" });
  const anchor = useLocation({ select: (l) => l.hash || undefined });
  const n = Number(number);
  const ref = useMemo<ThreadRef>(() => ({ owner, repo, number: n }), [owner, repo, n]);
  if (!Number.isInteger(n) || n < 1) {
    return <EmptyState icon={IconAlertTriangle} title="Not a thread" description={`"${number}" is not an issue or pull request number.`} />;
  }
  return <ThreadPage key={`${owner}/${repo}/${n}`} threadRef={ref} anchor={anchor} />;
}

function ThreadPage({ threadRef, anchor }: { threadRef: ThreadRef; anchor: string | undefined }) {
  const thread = useThread(threadRef);
  if (thread.isPending) return <Loading label="Loading the thread" />;
  if (thread.isError) {
    // A thread that is not there and one this person may not see answer
    // alike, and the page says no more than the API does.
    return isApiError(thread.error) && thread.error.status === 404 ? (
      <EmptyState
        icon={IconAlertTriangle}
        title="No such thread"
        description={`${threadRef.owner}/${threadRef.repo}#${threadRef.number} does not exist, or is in a repository you cannot see.`}
      />
    ) : (
      <Failed title="The thread did not load" error={thread.error} onRetry={() => void thread.refetch()} />
    );
  }
  return (
    <article className="mx-auto max-w-4xl space-y-6">
      <ThreadHeader thread={thread.data} />
      <Conversation threadRef={threadRef} thread={thread.data} anchor={anchor} />
    </article>
  );
}

function Loading({ label }: { label: string }) {
  return (
    <div role="status" aria-label={label} className="space-y-3">
      <Skeleton className="h-3 w-72" />
      <Skeleton className="h-6 w-2/3" />
      <Skeleton className="h-24 w-full" />
    </div>
  );
}

function Failed({ title, error, onRetry }: { title: string; error: Error; onRetry: () => void }) {
  return <RouteErrorLayout title={title} message={error.message} {...(isApiError(error) ? { status: error.status, requestId: error.requestId } : {})} onRetry={onRetry} />;
}

const idOf = (t: Pick<Thread, "repository" | "number">) => `${t.repository.owner}/${t.repository.name}/${t.number}`;

// reviewSearch opens the review screen on one pull request, alone in its
// queue, and at a line when one is given.
export const reviewSearch = (id: string, at?: { file: string; line: number | undefined; side: "LEFT" | "RIGHT" }) => ({
  view: DEFAULT_VIEW,
  only: id,
  at: id,
  ...(at ? { file: at.file, ...(at.line ? { line: at.line, side: at.side } : {}) } : {}),
});

function StateBadge({ thread }: { thread: Thread }) {
  if (thread.draft) return <Badge variant="ignored">draft</Badge>;
  if (thread.state === "merged") return <Badge variant="success">merged</Badge>;
  if (thread.state === "open") return <Badge variant="info">open</Badge>;
  const reason = thread.state_reason === "not_planned" ? "closed as not planned" : thread.state_reason === "duplicate" ? "closed as a duplicate" : "closed";
  return <Badge variant={thread.kind === "issue" && thread.state_reason !== "not_planned" ? "success" : "ignored"}>{reason}</Badge>;
}

function ThreadHeader({ thread }: { thread: Thread }) {
  const pull = thread.kind === "pull";
  return (
    <header className="space-y-2">
      <div className="flex flex-wrap items-center gap-2 font-mono text-xs text-muted-foreground">
        <span>
          {thread.repository.owner}/{thread.repository.name}
          <span className="text-foreground">#{thread.number}</span>
        </span>
        <span>·</span>
        <span>{pull ? "pull request" : "issue"}</span>
        <span>·</span>
        <span>{thread.author.login}</span>
        {thread.author.bot ? <Badge variant="outline">bot</Badge> : null}
        <span>·</span>
        <Time iso={thread.last_activity_at} style="relative" />
        <a href={thread.url} target="_blank" rel="noopener noreferrer" className="ml-auto inline-flex items-center gap-1 hover:text-foreground">
          GitHub <IconExternalLink aria-hidden="true" className="size-3" />
          <span className="sr-only"> (opens in a new tab)</span>
        </a>
      </div>
      <h1 className="text-lg font-medium">{thread.title}</h1>
      <div className="flex flex-wrap items-center gap-1.5">
        <StateBadge thread={thread} />
        {thread.labels.map((l) => (
          <Badge key={l.name} variant="outline">
            {l.name}
          </Badge>
        ))}
        {thread.assignees.length > 0 ? (
          <span className="text-xs text-muted-foreground">assigned to {thread.assignees.map((a) => a.login).join(", ")}</span>
        ) : null}
        {pull && thread.state === "open" ? (
          <Button className="ml-auto" size="sm" nativeButton={false} render={<Link to="/review" search={reviewSearch(idOf(thread))} />}>
            Review
          </Button>
        ) : null}
      </div>
      {!thread.bodies_stored ? (
        <p role="note" className="rounded-md border bg-muted/40 px-3 py-2 text-sm text-muted-foreground">
          lore keeps no comment bodies here.{" "}
          <a href={thread.url} target="_blank" rel="noopener noreferrer" className="font-medium underline underline-offset-2">
            Read the conversation on GitHub
          </a>
          .
        </p>
      ) : thread.body ? (
        // Someone else's text from GitHub: Markdown sanitises it.
        <Markdown className="text-muted-foreground">{thread.body}</Markdown>
      ) : (
        <p className="text-sm italic text-muted-foreground">No description.</p>
      )}
    </header>
  );
}

function Conversation({ threadRef, thread, anchor }: { threadRef: ThreadRef; thread: Thread; anchor: string | undefined }) {
  // The page reads from the entry it was opened at; following a link to
  // another entry later only moves the highlight.
  const [opened] = useState(anchor);
  const entries = useEntries(threadRef, opened);
  const items = useMemo(() => entriesOf(entries.data), [entries.data]);
  const scrolled = useRef(false);

  // A link to one entry opens with it in view, once, when it has loaded.
  useEffect(() => {
    if (!opened || scrolled.current || !items.some((e) => e.id === opened)) return;
    scrolled.current = true;
    document.getElementById(opened)?.scrollIntoView?.({ block: "start" });
  }, [opened, items]);

  if (entries.isPending) return <Loading label="Loading the conversation" />;
  if (entries.isError) return <Failed title="The conversation did not load" error={entries.error} onRetry={() => void entries.refetch()} />;

  return (
    <section aria-label="Conversation" className="space-y-3">
      {entries.hasPreviousPage ? (
        <Button variant="outline" size="sm" disabled={entries.isFetchingPreviousPage} onClick={() => void entries.fetchPreviousPage()}>
          {entries.isFetchingPreviousPage ? "Loading…" : "Show earlier"}
        </Button>
      ) : null}
      <ol className="space-y-3">
        {items.map((e) => (
          <li key={e.id} id={e.id} className={cn("scroll-mt-16", e.id === anchor && "rounded-lg ring-2 ring-ring/50")}>
            <EntryView entry={e} thread={thread} />
          </li>
        ))}
      </ol>
      {entries.hasNextPage ? (
        <Button variant="outline" size="sm" disabled={entries.isFetchingNextPage} onClick={() => void entries.fetchNextPage()}>
          {entries.isFetchingNextPage ? "Loading…" : "Show later"}
        </Button>
      ) : null}
    </section>
  );
}

function EntryView({ entry, thread }: { entry: Entry; thread: Thread }) {
  if (entry.kind === "event") return <EventLine entry={entry} />;
  return (
    <div className="rounded-lg border bg-card">
      <div className="flex flex-wrap items-center gap-2 border-b px-3 py-2 text-xs text-muted-foreground">
        <span className="font-mono text-foreground">{entry.author?.login ?? "ghost"}</span>
        {entry.author?.bot ? <Badge variant="outline">bot</Badge> : null}
        {entry.kind === "review" ? <ReviewState state={entry.review_state} /> : null}
        <Time iso={entry.at} style="relative" />
        <a href={`#${entry.id}`} className="ml-auto inline-flex items-center gap-1 hover:text-foreground" aria-label="Link to this">
          <IconLink aria-hidden="true" className="size-3.5" />
        </a>
      </div>
      <div className="space-y-3 px-3 py-2">
        <Body text={entry.body} thread={thread} />
        {entry.comments?.map((c) => <LineComment key={c.id} comment={c} thread={thread} />)}
        {entry.review_comment ? <LineComment comment={entry.review_comment} thread={thread} bare /> : null}
      </div>
    </div>
  );
}

function Body({ text, thread }: { text: string | undefined; thread: Thread }) {
  if (!thread.bodies_stored) {
    return (
      <a href={thread.url} target="_blank" rel="noopener noreferrer" className="text-sm text-muted-foreground underline underline-offset-2">
        Not kept by lore: read it on GitHub
      </a>
    );
  }
  return text ? <Markdown>{text}</Markdown> : null;
}

function ReviewState({ state }: { state: Entry["review_state"] }) {
  switch (state) {
    case "approved":
      return <Badge variant="success">approved</Badge>;
    case "changes_requested":
      return <Badge variant="destructive">changes requested</Badge>;
    case "dismissed":
      return <Badge variant="ignored">dismissed</Badge>;
    default:
      return <Badge variant="muted">reviewed</Badge>;
  }
}

// hunkTail is the end of a diff hunk: the lines the comment was made on.
const hunkTail = (hunk: string) => hunk.split("\n").slice(-4).join("\n");

// LineComment is a comment on a line of the diff, with the lines GitHub
// kept with it and, on a pull request, a link to that line in review.
function LineComment({ comment, thread, bare }: { comment: ReviewComment; thread: Thread; bare?: boolean }) {
  const line = comment.line ?? comment.original_line;
  const where = `${comment.path}${line ? `:${line}` : ""}`;
  return (
    <div className="space-y-2 rounded-md border bg-background">
      <div className="flex flex-wrap items-center gap-2 border-b px-3 py-1.5 font-mono text-xs text-muted-foreground">
        <span className="truncate text-foreground">{where}</span>
        {comment.outdated ? <Badge variant="muted">outdated</Badge> : null}
        {thread.kind === "pull" && !comment.outdated ? (
          <Link to="/review" search={reviewSearch(idOf(thread), { file: comment.path, line: comment.line, side: comment.side })} className="ml-auto hover:text-foreground">
            View in the diff
          </Link>
        ) : null}
      </div>
      {comment.diff_hunk ? <pre className="overflow-x-auto px-3 font-mono text-xs text-muted-foreground">{hunkTail(comment.diff_hunk)}</pre> : null}
      <div className="space-y-1 px-3 pb-2">
        {bare ? null : (
          <div className="flex items-center gap-2 text-xs text-muted-foreground">
            <span className="font-mono text-foreground">{comment.author.login}</span>
            <Time iso={comment.created_at} style="relative" />
          </div>
        )}
        <Body text={comment.body} thread={thread} />
      </div>
    </div>
  );
}

// sentence says what an event was, in words, without its actor.
export function sentence(entry: Pick<Entry, "event" | "subject">): string {
  const s = entry.subject ?? "";
  switch (entry.event) {
    case "opened":
      return "opened this";
    case "closed":
      return "closed this";
    case "reopened":
      return "reopened this";
    case "merged":
      return "merged this";
    case "head_changed":
      return s ? `pushed ${s.slice(0, 7)}` : "pushed";
    case "labeled":
      return `added the label ${s}`;
    case "unlabeled":
      return `removed the label ${s}`;
    case "assigned":
      return `assigned ${s}`;
    case "unassigned":
      return `unassigned ${s}`;
    case "review_requested":
      return `asked ${s} for a review`;
    case "review_request_removed":
      return `no longer asks ${s} for a review`;
    case "ready_for_review":
      return "marked this ready for review";
    case "converted_to_draft":
      return "marked this a draft";
    default:
      return entry.event ?? "";
  }
}

function EventLine({ entry }: { entry: Entry }) {
  const words = sentence(entry);
  return (
    <p className="flex items-center gap-2 px-3 text-xs text-muted-foreground">
      <span aria-hidden="true" className="size-1.5 rounded-full bg-border" />
      {entry.author ? (
        <span>
          <span className="font-mono text-foreground">{entry.author.login}</span> {words}
        </span>
      ) : (
        <span>{words.charAt(0).toUpperCase() + words.slice(1)}</span>
      )}
      <Time iso={entry.at} style="relative" />
    </p>
  );
}
