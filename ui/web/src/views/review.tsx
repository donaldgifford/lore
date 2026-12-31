import { EmptyState } from "@donaldgifford/design-system/blocks/empty-state";
import { SegmentedControl } from "@donaldgifford/design-system/blocks/segmented-control";
import { Time } from "@donaldgifford/design-system/blocks/time";
import { Badge } from "@donaldgifford/design-system/components/badge";
import { Button } from "@donaldgifford/design-system/components/button";
import { Checkbox } from "@donaldgifford/design-system/components/checkbox";
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@donaldgifford/design-system/components/dialog";
import { Skeleton } from "@donaldgifford/design-system/components/skeleton";
import { Textarea } from "@donaldgifford/design-system/components/textarea";
import { isApiError } from "@donaldgifford/design-system/lib/errors";
import { cn } from "@donaldgifford/design-system/lib/utils";
import { RouteErrorLayout } from "@donaldgifford/design-system/shell/route-error";
import { Kbd } from "@donaldgifford/design-system/shell/top-bar";
import { IconAlertTriangle, IconArrowLeft, IconChecks, IconCircleCheck, IconExternalLink, IconGitCommit } from "@tabler/icons-react";
import { useQueryClient } from "@tanstack/react-query";
import { Link, useNavigate, useRouter, useSearch } from "@tanstack/react-router";
import { type RefObject, use, useEffect, useMemo, useRef, useState } from "react";
import { toast } from "sonner";

import {
  type Diff,
  type Draft,
  type DraftComment,
  parseRef,
  type Pull,
  type PullRef,
  type ReviewComment,
  type ReviewEvent,
  reviewKeys,
  useDiff,
  useDraft,
  usePrefetchPull,
  usePull,
  useReviewComments,
  useSetViewed,
  useViewerReview,
  type ViewerReview,
} from "../api/review";
import { type Narrow, parseNarrow } from "../api/inbox";
import { ChecksBadge, Delta, OwnReviewBadge, ReviewBadge, StateBadge } from "../components/badges";
import { type DiffLineAnnotation, DiffScroller, type DiffStyle, DiffWorkers, type FileDiffMetadata, filesOf, PatchFile, type SelectedLineRange } from "../components/diff";
import { Markdown } from "../components/markdown";
import { parseSearchPage, searchParams } from "../api/search";
import { useKeys } from "../lib/keys";
import { type SaveState, typingDelayMs, useDraftEditor } from "../review/draft";
import { useQueue } from "../review/queue";
import { type Submission, useConfirm, useSubmit } from "../review/submit";
import { diffSide, type Place, placeOf, type Thread, threadsOf } from "../review/threads";
import { WorkerFactoryContext } from "../review/workers";
import { useMe } from "../session";
import { type ViewId, VIEWS } from "./views";

// ReviewView walks a queue: the pull requests of an inbox view, or a
// selection from it. The queue is fixed when the screen opens, so a
// reviewed pull request stays in place instead of the list shifting
// under the reader.
export function ReviewView() {
  const { view, at, only, owner, repo, author, back } = useSearch({ from: "/shell/review" });
  const narrow = parseNarrow({ owner, repo, author });
  const navigate = useNavigate();
  const queue = useQueue(view, narrow, only, at);
  const prefetch = usePrefetchPull();
  const workers = use(WorkerFactoryContext);

  const found = at ? queue.items.findIndex((item) => item.id === at) : 0;
  const index = Math.max(0, found);
  const item = queue.items[index];
  const next = queue.items[index + 1]?.id;
  const backLink = useBackLink(view, narrow, back);
  const label = back ? "Search" : (VIEWS.find((v) => v.id === view)?.label ?? "Inbox");

  // The next pull request is asked for while this one is being read.
  useEffect(() => {
    const ref = parseRef(next);
    if (ref) prefetch(ref);
    // prefetch is a new function each render and does the same thing.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [next]);

  const go = (to: number) => {
    const target = queue.items[to];
    if (target) void navigate({ to: "/review", search: { view, ...narrow, at: target.id, ...(only ? { only } : {}), ...(back ? { back } : {}) } });
  };

  if (queue.isPending) {
    return <Loading label="Loading the queue" />;
  }
  if (queue.error && !item) {
    return <Failed title="The queue did not load" error={queue.error} onRetry={queue.retry} />;
  }
  if (!item) {
    return (
      <EmptyState
        icon={IconChecks}
        title="Nothing to review"
        description={`${label} is empty.`}
        action={
          <Button variant="outline" size="sm" nativeButton={false} render={backLink}>
            {back ? "Back to the search" : "Back to the inbox"}
          </Button>
        }
      />
    );
  }

  return (
    <DiffWorkers factory={workers}>
      <div className="space-y-4">
        <QueueBar label={label} view={view} narrow={narrow} back={back} index={index} length={queue.items.length} go={go} />
        {/* Keyed by the pull request, so a draft, a selection or an open editor never carries over. */}
        <Review key={item.id} id={item.id} reason={item.reason} onPrevious={() => go(index - 1)} onNext={() => go(index + 1)} />
      </div>
    </DiffWorkers>
  );
}

// backLink is the way out of the queue: to the search it was made from,
// or to the inbox view it walks.
function useBackLink(view: ViewId, narrow: Narrow, back: string | undefined) {
  const router = useRouter();
  if (back) {
    const search = parseSearchPage(router.options.parseSearch(back.slice("/search".length)));
    return <Link to="/search" search={searchParams(search)} />;
  }
  return <Link to="/" search={{ view, ...narrow }} />;
}

interface QueueBarProps {
  label: string;
  view: ViewId;
  narrow: Narrow;
  back: string | undefined;
  index: number;
  length: number;
  go: (to: number) => void;
}

function QueueBar({ label, view, narrow, back, index, length, go }: QueueBarProps) {
  return (
      <div className="flex items-center gap-3 text-xs text-muted-foreground">
        <Button variant="ghost" size="sm" nativeButton={false} render={useBackLink(view, narrow, back)}>
          <IconArrowLeft aria-hidden="true" className="size-3.5" />
          {label}
        </Button>
        <span className="font-mono tabular-nums">
          {index + 1} of {length}
        </span>
        <div className="ml-auto flex items-center gap-1.5">
          <Button variant="outline" size="sm" disabled={index === 0} onClick={() => go(index - 1)}>
            Previous <Kbd>k</Kbd>
          </Button>
          <Button variant="outline" size="sm" disabled={index >= length - 1} onClick={() => go(index + 1)}>
            Next <Kbd>j</Kbd>
          </Button>
        </div>
      </div>
  );
}

function Loading({ label }: { label: string }) {
  return (
    <div role="status" aria-label={label} className="space-y-3">
      <Skeleton className="h-3 w-72" />
      <Skeleton className="h-6 w-2/3" />
      <Skeleton className="h-3 w-48" />
      <Skeleton className="h-40 w-full" />
    </div>
  );
}

function Failed({ title, error, onRetry }: { title: string; error: Error; onRetry: () => void }) {
  return (
    <RouteErrorLayout
      title={title}
      message={error.message}
      {...(isApiError(error) ? { status: error.status, requestId: error.requestId } : {})}
      onRetry={onRetry}
    />
  );
}

interface ReviewProps {
  id: string;
  reason: string;
  onPrevious: () => void;
  onNext: () => void;
}

// Review loads one pull request: its header first, then the reviewer's
// own draft for the head commit the header names.
function Review({ id, reason, onPrevious, onNext }: ReviewProps) {
  const ref = useMemo(() => parseRef(id), [id]);
  useKeys({ j: onNext, k: onPrevious });
  if (!ref) {
    return <EmptyState icon={IconAlertTriangle} title="Not a pull request" description={`"${id}" does not name one.`} />;
  }
  return <Header pullRef={ref} reason={reason} />;
}

function Header({ pullRef, reason }: { pullRef: PullRef; reason: string }) {
  const pull = usePull(pullRef);
  if (pull.isPending) {
    return <Loading label="Loading the pull request" />;
  }
  if (pull.isError) {
    // A pull request that is not there and one this person may not see
    // answer alike, and the screen says no more than the API does.
    return isApiError(pull.error) && pull.error.status === 404 ? (
      <EmptyState
        icon={IconAlertTriangle}
        title="No such pull request"
        description={`${pullRef.owner}/${pullRef.repo}#${pullRef.number} does not exist, or is in a repository you cannot see.`}
      />
    ) : (
      <Failed title="The pull request did not load" error={pull.error} onRetry={() => void pull.refetch()} />
    );
  }
  // Keyed by the head: a push starts a new review, with its own draft.
  return <AtHead key={pull.data.head_sha} pullRef={pullRef} pull={pull.data} reason={reason} />;
}

function AtHead({ pullRef, pull, reason }: { pullRef: PullRef; pull: Pull; reason: string }) {
  const draft = useDraft(pullRef, pull.head_sha);
  const mine = useViewerReview(pullRef, pull);
  return (
    <>
      <PullHeader pull={pull} reason={reason} mine={mine} />
      {draft.isPending ? (
        <Loading label="Loading your draft" />
      ) : draft.isError ? (
        <Failed title="Your draft did not load" error={draft.error} onRetry={() => void draft.refetch()} />
      ) : (
        <Body pullRef={pullRef} pull={pull} initial={draft.data} mine={mine} />
      )}
    </>
  );
}

const short = (sha: string) => sha.slice(0, 7);

function PullHeader({ pull, reason, mine }: { pull: Pull; reason: string; mine: ViewerReview | undefined }) {
  return (
    <header className="space-y-2">
      <div className="flex flex-wrap items-center gap-2 font-mono text-xs text-muted-foreground">
        <span>
          {pull.repository.owner}/{pull.repository.name}
          <span className="text-foreground">#{pull.number}</span>
        </span>
        <span>·</span>
        <span>{pull.author.login}</span>
        {pull.author.bot ? <Badge variant="outline">bot</Badge> : null}
        <span>·</span>
        <span>
          {pull.head_ref} → {pull.base_ref}
        </span>
        <span>·</span>
        <span>
          head <span className="text-foreground">{short(pull.head_sha)}</span>
        </span>
        <span>·</span>
        <Time iso={pull.last_activity_at} style="relative" />
        <Link
          to="/t/$owner/$repo/$number"
          params={{ owner: pull.repository.owner, repo: pull.repository.name, number: String(pull.number) }}
          className="ml-auto hover:text-foreground"
        >
          Conversation
        </Link>
        <a href={pull.url} target="_blank" rel="noopener noreferrer" className="inline-flex items-center gap-1 hover:text-foreground">
          GitHub <IconExternalLink aria-hidden="true" className="size-3" />
          <span className="sr-only"> (opens in a new tab)</span>
        </a>
      </div>
      <h1 className="text-lg font-medium">{pull.title}</h1>
      <div className="flex flex-wrap items-center gap-1.5">
        <StateBadge pull={pull} />
        <ChecksBadge checks={pull.checks} />
        <ReviewBadge review={pull.review_decision} />
        {mine ? <OwnReviewBadge state={mine.state} stale={mine.commit_sha !== pull.head_sha} /> : null}
        {pull.labels.map((l) => (
          <Badge key={l.name} variant="outline">
            {l.name}
          </Badge>
        ))}
        {reason ? <span className="ml-2 text-xs text-muted-foreground">{reason}</span> : null}
      </div>
      {/* The description is someone else's text from GitHub: Markdown sanitises it. */}
      {pull.body ? <Markdown className="max-w-3xl text-muted-foreground">{pull.body}</Markdown> : null}
    </header>
  );
}

// A line of a diff carries either a conversation already on GitHub, one
// of this person's unsent comments, or the editor for a new one.
type Note = { kind: "thread"; thread: Thread } | { kind: "draft"; draft: DraftComment } | { kind: "editor" };

interface Editing {
  path: string;
  place: Place;
}

interface BodyProps {
  pullRef: PullRef;
  pull: Pull;
  initial: Draft;
  // mine is the reader's own review as it stands, on this head or an
  // earlier one.
  mine: ViewerReview | undefined;
}

function Body({ pullRef, pull, initial, mine }: BodyProps) {
  const me = useMe();
  const diff = useDiff(pullRef, pull.head_sha);
  const comments = useReviewComments(pullRef);
  const editor = useDraftEditor(pullRef, pull.head_sha, initial);
  const { draft, change, state, retry } = editor;
  const setViewed = useSetViewed(pullRef, pull.head_sha);
  const { submission, submit, again } = useSubmit(pullRef, pull.head_sha, editor);
  const summary = useRef<HTMLTextAreaElement>(null);
  const client = useQueryClient();

  // What GitHub would refuse for want of words is asked for here.
  const said = draft.body.trim() !== "";
  const canComment = said || draft.comments.length > 0;
  const busy = submission.status === "sending" || submission.status === "sent";
  // A head the reader has approved is not approved a second time.
  const approvedHere = mine?.state === "approved" && mine.commit_sha === pull.head_sha;
  // another is the reader choosing to write a second review of a head
  // they have given a verdict on. Until then the panel shows the verdict,
  // unless they came back to a draft they had started.
  const [another, setAnother] = useState(() => initial.body !== "" || initial.comments.length > 0);
  const settled = mine !== undefined && mine.state !== "commented" && mine.commit_sha === pull.head_sha && !another && submission.status === "writing";
  const send = (event: ReviewEvent) => {
    if (event === "REQUEST_CHANGES" && !said) {
      summary.current?.focus();
      toast.info("Say what to change", { description: "A request for changes needs a summary." });
      return;
    }
    void submit(event);
  };
  const confirm = useConfirm<ReviewEvent>(send);
  // offered is whether the panel offers an event at all: an author
  // cannot review their own, and with actions off no one can here.
  const offered = (event: ReviewEvent) =>
    pull.actions_enabled && !busy && !settled && (event === "COMMENT" || !pull.is_author) && !(event === "APPROVE" && (submission.status === "moved" || approvedHere));
  const press = (event: ReviewEvent) => {
    if (offered(event)) confirm.press(event);
  };

  const files = useMemo(() => (diff.data ? filesOf(diff.data.patch) : []), [diff.data]);
  const threads = useMemo(() => threadsOf(comments.data ?? []), [comments.data]);

  const [viewed, setViewedPaths] = useState<ReadonlySet<string>>(() => new Set(initial.viewed));
  const [diffStyle, setDiffStyle] = useState<DiffStyle>("unified");
  const [fileAt, setFileAt] = useState(0);
  const [selection, setSelection] = useState<{ path: string; range: SelectedLineRange } | null>(null);
  const [editing, setEditing] = useState<Editing | null>(null);
  const [help, setHelp] = useState(false);
  const fileRefs = useRef<(HTMLElement | null)[]>([]);

  const viewedCount = files.filter((f) => viewed.has(f.name)).length;

  // Opened from a comment on the thread page: at its file, with its line
  // selected, once the diff is there.
  const target = useSearch({ from: "/shell/review", select: (s) => ({ file: s.file, line: s.line, side: s.side }) });
  const arrived = useRef(false);
  useEffect(() => {
    if (arrived.current || !target.file) return;
    const i = files.findIndex((f) => f.name === target.file);
    if (i < 0) return;
    arrived.current = true;
    setFileAt(i);
    fileRefs.current[i]?.scrollIntoView?.({ block: "start" });
    if (target.line) {
      const side = diffSide(target.side ?? "RIGHT");
      setSelection({ path: target.file, range: { start: target.line, end: target.line, side, endSide: side } });
    }
  }, [files, target.file, target.line, target.side]);

  const focusFile = (i: number) => {
    const next = Math.max(0, Math.min(i, files.length - 1));
    setFileAt(next);
    fileRefs.current[next]?.scrollIntoView({ block: "start", behavior: "smooth" });
  };

  // The mark shows at once and is taken back if the API refuses it.
  const mark = (path: string, on: boolean) => {
    const apply = (set: boolean) =>
      setViewedPaths((paths) => {
        const next = new Set(paths);
        if (set) next.add(path);
        else next.delete(path);
        return next;
      });
    apply(on);
    setViewed.mutate(
      { path, viewed: on },
      {
        onError: (error) => {
          apply(!on);
          toast.error("The viewed mark was not saved", { description: error.message });
        },
      },
    );
  };

  const startComment = () => {
    if (selection) {
      setEditing({ path: selection.path, place: placeOf(selection.range) });
    } else if (files[fileAt]) {
      toast.info("Select a line first", { description: "Click a line number, or drag across several." });
    }
  };

  useKeys({
    n: () => focusFile(fileAt + 1),
    p: () => focusFile(fileAt - 1),
    v: () => {
      const file = files[fileAt];
      if (!file) return;
      const marking = !viewed.has(file.name);
      mark(file.name, marking);
      if (marking) focusFile(fileAt + 1);
    },
    c: startComment,
    a: () => press("APPROVE"),
    r: () => press("REQUEST_CHANGES"),
    s: () => setDiffStyle((s) => (s === "unified" ? "split" : "unified")),
    o: () => window.open(pull.url, "_blank", "noopener,noreferrer"),
    "?": () => setHelp(true),
    Escape: () => {
      confirm.disarm();
      setEditing(null);
      setSelection(null);
    },
  });

  const notesFor = (path: string): DiffLineAnnotation<Note>[] => {
    const notes: DiffLineAnnotation<Note>[] = [];
    for (const thread of threads) {
      if (thread.root.path === path && thread.root.line !== undefined) {
        notes.push({ side: diffSide(thread.root.side), lineNumber: thread.root.line, metadata: { kind: "thread", thread } });
      }
    }
    for (const d of draft.comments.filter((d) => d.path === path)) {
      notes.push({ side: diffSide(d.side), lineNumber: d.line, metadata: { kind: "draft", draft: d } });
    }
    if (editing?.path === path) {
      notes.push({ side: diffSide(editing.place.side), lineNumber: editing.place.line, metadata: { kind: "editor" } });
    }
    return notes;
  };

  const renderNote = (annotation: DiffLineAnnotation<Note>) => {
    const note = annotation.metadata;
    if (note.kind === "thread") return <ThreadNote thread={note.thread} />;
    if (note.kind === "draft") {
      const { id } = note.draft;
      return <DraftNote draft={note.draft} author={me.login} onRemove={() => change({ ...draft, comments: draft.comments.filter((d) => d.id !== id) })} />;
    }
    return (
      <CommentEditor
        onCancel={() => setEditing(null)}
        onSave={(text) => {
          if (editing) {
            change({ ...draft, comments: [...draft.comments, { id: crypto.randomUUID(), path: editing.path, ...editing.place, body: text }] });
          }
          setEditing(null);
          setSelection(null);
        }}
      />
    );
  };

  return (
    <>
      <div className="grid gap-5 lg:grid-cols-[260px_minmax(0,1fr)]">
        <aside className="space-y-3 lg:sticky lg:top-14 lg:self-start">
          <div className="flex items-center justify-between text-xs text-muted-foreground">
            <span aria-label="Files viewed">
              Files{" "}
              <span className="font-mono tabular-nums">
                {viewedCount}/{files.length}
              </span>{" "}
              viewed
            </span>
            <Delta additions={pull.additions} deletions={pull.deletions} />
          </div>
          <ul className="max-h-[40dvh] overflow-y-auto rounded-lg border bg-card">
            {files.map((f, i) => (
              <li key={f.name} className="border-b last:border-b-0">
                <button
                  type="button"
                  onClick={() => focusFile(i)}
                  aria-current={i === fileAt ? "true" : undefined}
                  className={cn("flex w-full items-center gap-2 px-2.5 py-1.5 text-left font-mono text-xs hover:bg-muted", i === fileAt && "bg-muted/60", viewed.has(f.name) && "text-muted-foreground")}
                >
                  <span className={cn("size-1.5 shrink-0 rounded-full", viewed.has(f.name) ? "bg-success" : "bg-border")} aria-hidden="true" />
                  <span className="truncate [direction:rtl]" title={f.name}>
                    <bdi>{f.name}</bdi>
                  </span>
                </button>
              </li>
            ))}
          </ul>
          <SegmentedControl<DiffStyle>
            label="Diff layout"
            value={diffStyle}
            onValueChange={setDiffStyle}
            options={[
              { value: "unified", label: "Stacked" },
              { value: "split", label: "Split" },
            ]}
          />
          <ReviewPanel
            pull={pull}
            login={me.login}
            body={draft.body}
            onBody={(body) => change({ ...draft, body }, typingDelayMs)}
            summary={summary}
            comments={draft.comments.length}
            state={state}
            onRetry={retry}
            submission={submission}
            armed={confirm.armed}
            offered={offered}
            canComment={canComment}
            onPress={press}
            onComment={() => send("COMMENT")}
            mine={mine}
            settled={settled}
            onAgain={() => {
              again();
              setAnother(true);
            }}
            onReload={() => void client.invalidateQueries({ queryKey: reviewKeys.pull(pullRef) })}
          />
          <button type="button" onClick={() => setHelp(true)} className="text-xs text-muted-foreground hover:text-foreground">
            <Kbd>?</Kbd> keyboard shortcuts
          </button>
        </aside>

        <div className="min-w-0 space-y-4">
          {diff.isPending ? (
            <Loading label="Loading the diff" />
          ) : diff.isError ? (
            <Failed title="The diff did not load" error={diff.error} onRetry={() => void diff.refetch()} />
          ) : (
            <>
              {files.length === 0 && !diff.data.partial ? <p className="text-sm text-muted-foreground">This pull request changes no files.</p> : null}
              <DiffScroller className="space-y-4">
                {diff.data.partial ? <PartialNotice diff={diff.data} /> : null}
                {files.map((f, i) => (
                  <FileCard
                    key={f.name}
                    file={f}
                    refAt={(el) => {
                      fileRefs.current[i] = el;
                    }}
                    active={i === fileAt}
                    viewed={viewed.has(f.name)}
                    onViewed={() => mark(f.name, !viewed.has(f.name))}
                    onFocus={() => setFileAt(i)}
                    outdated={threads.filter((t) => t.root.path === f.name && t.root.line === undefined)}
                  >
                    <PatchFile<Note>
                      file={f}
                      diffStyle={diffStyle}
                      annotations={notesFor(f.name)}
                      renderAnnotation={renderNote}
                      selected={selection?.path === f.name ? selection.range : null}
                      onSelect={(range) => {
                        setFileAt(i);
                        setSelection(range ? { path: f.name, range } : null);
                      }}
                    />
                  </FileCard>
                ))}
              </DiffScroller>
            </>
          )}
        </div>
      </div>

      <ShortcutsDialog open={help} onOpenChange={setHelp} />
    </>
  );
}

// PartialNotice says the diff on screen is not all of it, and where the
// rest is.
function PartialNotice({ diff }: { diff: Diff }) {
  return (
    <div role="status" className="space-y-2 rounded-lg border border-warning/50 bg-warning/10 p-3 text-sm">
      <div className="flex items-start gap-2">
        <IconAlertTriangle aria-hidden="true" className="mt-0.5 size-4 shrink-0 text-warning" />
        <div className="space-y-1">
          <p className="font-medium">This is part of the diff</p>
          <p className="text-muted-foreground">
            GitHub would not render this pull request as one diff because of its size, so what is here was put together from the files it lists.
            {diff.omitted.length > 0 ? ` ${diff.omitted.length} ${diff.omitted.length === 1 ? "file has" : "files have"} no patch.` : ""}
            {diff.more_files ? " The pull request changes more files than are listed." : ""}
          </p>
          <a href={diff.url} target="_blank" rel="noopener noreferrer" className="inline-flex items-center gap-1 font-medium underline underline-offset-2">
            See the whole diff on GitHub <IconExternalLink aria-hidden="true" className="size-3" />
            <span className="sr-only"> (opens in a new tab)</span>
          </a>
        </div>
      </div>
      {diff.omitted.length > 0 ? (
        <ul className="space-y-0.5 pl-6 font-mono text-xs text-muted-foreground">
          {diff.omitted.map((f) => (
            <li key={f.path} className="flex items-center gap-2">
              <span className="truncate">{f.path}</span>
              <Badge variant="outline">{f.status}</Badge>
              <Delta additions={f.additions} deletions={f.deletions} />
            </li>
          ))}
        </ul>
      ) : null}
    </div>
  );
}

interface FileCardProps {
  file: FileDiffMetadata;
  active: boolean;
  viewed: boolean;
  onViewed: () => void;
  onFocus: () => void;
  refAt: (el: HTMLElement | null) => void;
  // outdated is the conversations on lines this diff no longer has.
  outdated: readonly Thread[];
  children: React.ReactNode;
}

function FileCard({ file, active, viewed, onViewed, onFocus, refAt, outdated, children }: FileCardProps) {
  return (
    <section ref={refAt} aria-label={file.name} onPointerDown={onFocus} className={cn("scroll-mt-14 overflow-hidden rounded-lg border bg-card", active && "border-ring")}>
      <div className="flex items-center gap-2 border-b bg-muted/60 px-3 py-1.5 font-mono text-xs">
        <span className="truncate">{file.prevName && file.prevName !== file.name ? `${file.prevName} → ${file.name}` : file.name}</span>
        {file.type !== "change" ? <Badge variant="outline">{file.type}</Badge> : null}
        <label className="ml-auto flex shrink-0 items-center gap-1.5 font-sans text-muted-foreground">
          <Checkbox checked={viewed} onCheckedChange={onViewed} />
          Viewed <Kbd>v</Kbd>
        </label>
      </div>
      {viewed ? null : (
        <>
          {outdated.length > 0 ? (
            <details className="border-b px-3 py-2 text-sm">
              <summary className="cursor-pointer text-xs text-muted-foreground">
                {outdated.length} {outdated.length === 1 ? "conversation" : "conversations"} on lines that have since changed
              </summary>
              {outdated.map((t) => (
                <div key={t.root.id}>
                  <pre className="mx-2 mt-2 overflow-x-auto rounded-md border bg-muted/40 p-2 font-mono text-xs">{t.root.diff_hunk}</pre>
                  <ThreadNote thread={t} />
                </div>
              ))}
            </details>
          ) : null}
          {children}
        </>
      )}
    </section>
  );
}

interface PanelProps {
  pull: Pull;
  login: string;
  body: string;
  onBody: (text: string) => void;
  summary: RefObject<HTMLTextAreaElement | null>;
  comments: number;
  state: SaveState;
  onRetry: () => void;
  submission: Submission;
  // armed is the event a first press is waiting to have confirmed.
  armed: ReviewEvent | null;
  offered: (event: ReviewEvent) => boolean;
  canComment: boolean;
  onPress: (event: ReviewEvent) => void;
  onComment: () => void;
  // mine is the reader's own review as it stands, and settled whether
  // the panel shows it in place of the editor.
  mine: ViewerReview | undefined;
  settled: boolean;
  onAgain: () => void;
  onReload: () => void;
}

const saveLabel: Record<SaveState, string> = { saved: "Draft saved", saving: "Saving the draft", failed: "The draft was not saved" };

const sentLabel: Record<ReviewEvent, string> = { APPROVE: "Approved on GitHub", REQUEST_CHANGES: "Changes requested on GitHub", COMMENT: "Review sent to GitHub" };
const mineLabel: Record<ViewerReview["state"], string> = { approved: "You approved", changes_requested: "You requested changes on", commented: "You commented on" };
const sendingLabel: Record<ReviewEvent, string> = { APPROVE: "Approving", REQUEST_CHANGES: "Requesting changes", COMMENT: "Sending" };

// ReviewPanel is the review being written, and where it goes to
// GitHub. It is kept in lore as it is typed. Sending it makes one
// review on GitHub, as the person signed in, on the commit the screen
// shows.
function ReviewPanel(props: PanelProps) {
  const { pull, login, body, onBody, summary, comments, state, onRetry, submission, armed, offered, canComment, onPress, onComment, mine } = props;
  if (submission.status === "sent") {
    return (
      <SentPanel title={sentLabel[submission.event]} url={submission.sent.url} onAgain={props.onAgain}>
        Your review of <span className="font-mono">{short(pull.head_sha)}</span> is on the pull request. The inbox catches up in a moment.
      </SentPanel>
    );
  }
  if (mine && props.settled) {
    return (
      <SentPanel title={`${mineLabel[mine.state]} ${short(mine.commit_sha)}`} url={pull.url} onAgain={props.onAgain}>
        Your review is on the pull request, sent <Time iso={mine.submitted_at} style="relative" />. This is still the head.
      </SentPanel>
    );
  }
  const approvedHere = mine?.state === "approved" && mine.commit_sha === pull.head_sha;
  const sending = submission.status === "sending" ? submission.event : null;
  return (
    <div className="space-y-2 rounded-lg border bg-card p-3">
      <Textarea ref={summary} value={body} onChange={(e) => onBody(e.target.value)} placeholder="Review summary (optional)" rows={3} aria-label="Review summary" disabled={sending !== null} />
      <div className="flex items-center justify-between gap-2 text-xs text-muted-foreground">
        <span>{comments === 0 ? "No line comments yet." : `${comments} line comment${comments === 1 ? "" : "s"} in this review.`}</span>
        <span role="status" className={cn("shrink-0", state === "failed" && "text-destructive")}>
          {saveLabel[state]}
          {state === "failed" ? (
            <Button variant="ghost" size="xs" className="ml-1" onClick={onRetry}>
              Retry
            </Button>
          ) : null}
        </span>
      </div>
      {mine ? <MineNote mine={mine} head={pull.head_sha} /> : null}
      {submission.status === "moved" ? <MovedNotice shown={pull.head_sha} head={submission.moved.headSha} changesUrl={submission.moved.changesUrl} onReload={props.onReload} /> : null}
      {submission.status === "failed" ? <FailedNotice error={submission.error} /> : null}
      {!pull.actions_enabled ? (
        <p className="text-xs text-muted-foreground">lore is read only here: reviews are made on GitHub. Your summary and line comments are still kept as your draft.</p>
      ) : (
        <>
          {pull.is_author ? (
            <p className="text-xs text-muted-foreground">This is your pull request: GitHub does not let you approve it or request changes.</p>
          ) : (
            <>
              <Button className="w-full" disabled={!offered("APPROVE")} onClick={() => onPress("APPROVE")}>
                {sending === "APPROVE" ? sendingLabel.APPROVE : approvedHere ? "Approved" : armed === "APPROVE" ? "Press again to approve" : "Approve"}
              </Button>
              <Button className="w-full" variant="outline" disabled={!offered("REQUEST_CHANGES")} onClick={() => onPress("REQUEST_CHANGES")}>
                {sending === "REQUEST_CHANGES" ? sendingLabel.REQUEST_CHANGES : armed === "REQUEST_CHANGES" ? "Press again to request changes" : "Request changes"}
              </Button>
              <p className="text-xs text-muted-foreground">
                <Kbd>a</Kbd> approves and <Kbd>r</Kbd> requests changes, each pressed twice.
              </p>
            </>
          )}
          <Button className="w-full" variant="ghost" disabled={!offered("COMMENT") || !canComment} onClick={onComment}>
            {sending === "COMMENT" ? sendingLabel.COMMENT : "Comment only"}
          </Button>
          <p className="text-xs text-muted-foreground">
            Sent to GitHub as @{login}&rsquo;s review of <span className="font-mono">{short(pull.head_sha)}</span>. Until then it is kept here as your draft.
          </p>
          {!pull.is_author && !pull.viewer_can_push ? (
            <p className="text-xs text-muted-foreground">You can read this repository and not write to it: GitHub records your approval, and does not count it toward the reviews the branch requires.</p>
          ) : null}
        </>
      )}
    </div>
  );
}

// external is a URL the API gave, when it is a web page: nothing else
// becomes a link.
const external = (url: string | undefined) => (url?.startsWith("https://") ? url : undefined);

// MineNote says, above a review being written, what the reader has
// already said of this pull request and of which commit.
function MineNote({ mine, head }: { mine: ViewerReview; head: string }) {
  return (
    <p className="text-xs text-muted-foreground">
      {mineLabel[mine.state]} <span className="font-mono">{short(mine.commit_sha)}</span> <Time iso={mine.submitted_at} style="relative" />.
      {mine.commit_sha === head ? "" : " The head has moved since: what you send now is a review of the new one."}
    </p>
  );
}

// SentPanel stands where the editor was once the reader's review is on
// GitHub: the one just sent, or the one found there on coming back.
function SentPanel({ title, url, onAgain, children }: { title: string; url: string; onAgain: () => void; children: React.ReactNode }) {
  const page = external(url);
  return (
    <div role="status" className="space-y-2 rounded-lg border border-success/40 bg-success/10 p-3 text-sm">
      <div className="flex items-start gap-2">
        <IconCircleCheck className="mt-0.5 size-4 shrink-0 text-success" aria-hidden="true" />
        <div className="min-w-0 space-y-1">
          <p className="font-medium">{title}</p>
          <p className="text-xs text-muted-foreground">{children}</p>
        </div>
      </div>
      <div className="flex flex-wrap items-center gap-2">
        {page ? (
          <a href={page} target="_blank" rel="noopener noreferrer" className="inline-flex items-center gap-1 font-medium underline underline-offset-2">
            See it on GitHub <IconExternalLink aria-hidden="true" className="size-3" />
          </a>
        ) : null}
        <Button size="sm" variant="ghost" onClick={onAgain}>
          Write another
        </Button>
        <span className="text-xs text-muted-foreground">
          <Kbd>j</Kbd> next pull request
        </span>
      </div>
    </div>
  );
}

// MovedNotice says why an approval was not made: the pull request has
// commits the person was not shown.
function MovedNotice({ shown, head, changesUrl, onReload }: { shown: string; head: string; changesUrl: string | undefined; onReload: () => void }) {
  const changes = external(changesUrl);
  return (
    <div role="alert" className="space-y-2 rounded-md border border-warning/50 bg-warning/10 p-2.5 text-xs">
      <div className="flex items-start gap-2">
        <IconGitCommit className="mt-0.5 size-4 shrink-0 text-warning" aria-hidden="true" />
        <div className="min-w-0 space-y-1">
          <p className="text-sm font-medium">Not approved: the pull request has new commits</p>
          <p className="text-muted-foreground">
            You were shown <span className="font-mono">{short(shown)}</span>, and the head is now <span className="font-mono">{short(head)}</span>. Nothing was sent to GitHub.
          </p>
        </div>
      </div>
      <div className="flex flex-wrap items-center gap-2">
        {changes ? (
          <a href={changes} target="_blank" rel="noopener noreferrer" className="inline-flex items-center gap-1 font-medium underline underline-offset-2">
            See what changed <IconExternalLink aria-hidden="true" className="size-3" />
          </a>
        ) : null}
        <Button size="xs" onClick={onReload}>
          Review the new head
        </Button>
      </div>
    </div>
  );
}

// FailedNotice says a review was not sent. GitHub's refusal is shown as
// GitHub's, in its words: they are text, never markup.
function FailedNotice({ error }: { error: Error }) {
  const github = isApiError(error) && error.reason === "github_refused";
  return (
    <div role="alert" className="space-y-1 rounded-md border border-destructive/40 bg-destructive/10 p-2.5 text-xs">
      <p className="text-sm font-medium">{github ? "GitHub refused the review" : "The review was not sent"}</p>
      <p className="whitespace-pre-wrap text-muted-foreground">{github ? `GitHub said: ${error.message}` : error.message}</p>
      <p className="text-muted-foreground">Your draft is kept. {github ? "" : "Try again when you are ready."}</p>
      {isApiError(error) && error.requestId ? <p className="font-mono text-muted-foreground">request {error.requestId}</p> : null}
    </div>
  );
}

// Comment bodies are text from GitHub: rendered as text, never markup.
function ThreadNote({ thread }: { thread: Thread }) {
  return (
    <div className="m-2 max-w-3xl divide-y rounded-md border bg-background font-sans text-sm">
      {thread.comments.map((c) => (
        <Comment key={c.id} comment={c} />
      ))}
    </div>
  );
}

function Comment({ comment }: { comment: ReviewComment }) {
  return (
    <div className="space-y-1 px-3 py-2">
      <div className="flex items-center gap-2 text-xs text-muted-foreground">
        <span className="font-mono text-foreground">{comment.author.login}</span>
        {comment.author.bot ? <Badge variant="outline">bot</Badge> : null}
        <Time iso={comment.created_at} style="relative" />
      </div>
      <Markdown>{comment.body}</Markdown>
    </div>
  );
}

function DraftNote({ draft, author, onRemove }: { draft: DraftComment; author: string; onRemove: () => void }) {
  return (
    <div className="m-2 max-w-3xl space-y-1 rounded-md border border-dashed bg-background px-3 py-2 font-sans text-sm">
      <div className="flex items-center gap-2 text-xs text-muted-foreground">
        <span className="font-mono text-foreground">{author}</span>
        <Badge variant="warning">draft</Badge>
        {draft.start_line ? (
          <span className="font-mono">
            lines {draft.start_line}–{draft.line}
          </span>
        ) : null}
        <Button variant="ghost" size="xs" className="ml-auto" onClick={onRemove}>
          Discard
        </Button>
      </div>
      <p className="whitespace-pre-wrap">{draft.body}</p>
    </div>
  );
}

function CommentEditor({ onSave, onCancel }: { onSave: (text: string) => void; onCancel: () => void }) {
  const [text, setText] = useState("");
  const save = () => text.trim() !== "" && onSave(text.trim());
  return (
    <div className="m-2 max-w-3xl space-y-2 rounded-md border bg-background p-2 font-sans">
      <Textarea
        autoFocus
        value={text}
        onChange={(e) => setText(e.target.value)}
        onKeyDown={(e) => {
          if (e.key === "Enter" && (e.metaKey || e.ctrlKey)) save();
          if (e.key === "Escape") onCancel();
        }}
        rows={3}
        placeholder="Comment on this line"
        aria-label="Line comment"
      />
      <div className="flex items-center gap-2">
        <Button size="sm" disabled={text.trim() === ""} onClick={save}>
          Add to review <Kbd>⌘↵</Kbd>
        </Button>
        <Button size="sm" variant="ghost" onClick={onCancel}>
          Cancel <Kbd>esc</Kbd>
        </Button>
      </div>
    </div>
  );
}

const shortcuts: readonly [string, string][] = [
  ["j / k", "Next and previous pull request"],
  ["n / p", "Next and previous file"],
  ["v", "Mark the file viewed and move on"],
  ["c", "Comment on the selected lines"],
  ["a a", "Approve: the second press confirms"],
  ["r r", "Request changes: the second press confirms"],
  ["s", "Stacked or split diff"],
  ["o", "Open on GitHub"],
  ["esc", "Clear the selection, cancel"],
];

function ShortcutsDialog({ open, onOpenChange }: { open: boolean; onOpenChange: (open: boolean) => void }) {
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>Keyboard shortcuts</DialogTitle>
          <DialogDescription>The review screen is driven from the keyboard.</DialogDescription>
        </DialogHeader>
        <dl className="grid grid-cols-[auto_1fr] gap-x-4 gap-y-2 text-sm">
          {shortcuts.map(([key, does]) => (
            <div key={key} className="contents">
              <dt>
                <Kbd>{key}</Kbd>
              </dt>
              <dd className="text-muted-foreground">{does}</dd>
            </div>
          ))}
        </dl>
      </DialogContent>
    </Dialog>
  );
}
