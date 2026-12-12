import { EmptyState } from "@donaldgifford/design-system/blocks/empty-state";
import { SegmentedControl } from "@donaldgifford/design-system/blocks/segmented-control";
import { Time } from "@donaldgifford/design-system/blocks/time";
import { Badge } from "@donaldgifford/design-system/components/badge";
import { Button } from "@donaldgifford/design-system/components/button";
import { Checkbox } from "@donaldgifford/design-system/components/checkbox";
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@donaldgifford/design-system/components/dialog";
import { Textarea } from "@donaldgifford/design-system/components/textarea";
import { cn } from "@donaldgifford/design-system/lib/utils";
import { Kbd } from "@donaldgifford/design-system/shell/top-bar";
import { IconArrowLeft, IconChecks, IconExternalLink } from "@tabler/icons-react";
import { Link, useNavigate, useSearch } from "@tanstack/react-router";
import { useEffect, useMemo, useRef, useState } from "react";
import { toast } from "sonner";

import { ChecksBadge, Delta, ReviewBadge, StateBadge } from "../components/badges";
import { type DiffLineAnnotation, type DiffStyle, type FileDiffMetadata, filesOf, PatchFile, type SelectedLineRange } from "../components/diff";
import { useKeys } from "../lib/keys";
import { githubURL, ME, type Pull, type ReviewComment, type Side, slug, type ViewId, VIEWS } from "../mock/data";
import { type DraftComment, useStore, type Verdict } from "../mock/store";

export interface ReviewSearch {
  view: ViewId;
  // at is the pull request on screen, as owner/repo/number.
  at?: string | undefined;
  // only narrows the queue to a selection made in the inbox.
  only?: string | undefined;
}

export function parseReviewSearch(search: Record<string, unknown>): ReviewSearch {
  return {
    view: VIEWS.find((v) => v.id === search.view)?.id ?? "needs-review",
    at: typeof search.at === "string" ? search.at : undefined,
    only: typeof search.only === "string" ? search.only : undefined,
  };
}

// ReviewView walks a queue: the pull requests of an inbox view, or a
// selection from it. The queue is fixed when the screen opens, so a
// reviewed pull request stays in place, marked done, instead of the
// list shifting under the reader.
export function ReviewView() {
  const { view, at, only } = useSearch({ from: "/shell/review" });
  const navigate = useNavigate();
  const store = useStore();

  const [queue] = useState<readonly string[]>(() => (only ? only.split(",") : store.inView(view).map((p) => p.id)));
  const index = Math.max(0, at ? queue.indexOf(at) : 0);
  const id = queue[index];
  const pull = id ? store.find(id) : undefined;
  const label = VIEWS.find((v) => v.id === view)?.label ?? "Inbox";

  const go = (to: number) => {
    const next = queue[to];
    if (next) void navigate({ to: "/review", search: { view, at: next, ...(only ? { only } : {}) } });
  };

  if (!pull) {
    return (
      <EmptyState
        icon={IconChecks}
        title="Nothing to review"
        description={`${label} is empty.`}
        action={
          <Button variant="outline" size="sm" nativeButton={false} render={<Link to="/" search={{ view }} />}>
            Back to the inbox
          </Button>
        }
      />
    );
  }

  return (
    <div className="space-y-4">
      <div className="flex items-center gap-3 text-xs text-muted-foreground">
        <Button variant="ghost" size="sm" nativeButton={false} render={<Link to="/" search={{ view }} />}>
          <IconArrowLeft aria-hidden="true" className="size-3.5" />
          {label}
        </Button>
        <span className="font-mono tabular-nums">
          {index + 1} of {queue.length}
        </span>
        <QueueDots queue={queue} index={index} />
        <div className="ml-auto flex items-center gap-1.5">
          <Button variant="outline" size="sm" disabled={index === 0} onClick={() => go(index - 1)}>
            Previous <Kbd>k</Kbd>
          </Button>
          <Button variant="outline" size="sm" disabled={index >= queue.length - 1} onClick={() => go(index + 1)}>
            Next <Kbd>j</Kbd>
          </Button>
        </div>
      </div>
      {/* Keyed by the pull request, so drafts, selection and the armed approval never carry over. */}
      <Review key={pull.id} pull={pull} onPrevious={() => go(index - 1)} onNext={() => go(index + 1)} last={index >= queue.length - 1} />
    </div>
  );
}

function QueueDots({ queue, index }: { queue: readonly string[]; index: number }) {
  const { submitted } = useStore();
  return (
    <span className="flex items-center gap-1" aria-hidden="true">
      {queue.map((id, i) => (
        <span key={id} className={cn("size-1.5 rounded-full", submitted.has(id) ? "bg-success" : "bg-border", i === index && "ring-2 ring-ring")} />
      ))}
    </span>
  );
}

// A line of a diff carries either a comment thread already on GitHub,
// this session's unsent drafts, or the editor for a new one.
type Note = { kind: "thread"; comments: readonly ReviewComment[] } | { kind: "draft"; draft: DraftComment } | { kind: "editor" };

interface Editing {
  path: string;
  side: Side;
  line: number;
}

const verdictToast: Record<Verdict, string> = { approve: "Approved", request_changes: "Changes requested", comment: "Review sent" };

function Review({ pull, onPrevious, onNext, last }: { pull: Pull; onPrevious: () => void; onNext: () => void; last: boolean }) {
  const store = useStore();
  const files = useMemo(() => filesOf(pull.patch), [pull.patch]);
  const drafts = store.drafts.get(pull.id) ?? [];
  const done = store.submitted.get(pull.id);
  const mine = pull.author === ME;

  const [diffStyle, setDiffStyle] = useState<DiffStyle>("unified");
  const [fileAt, setFileAt] = useState(0);
  const [selection, setSelection] = useState<{ path: string; range: SelectedLineRange } | null>(null);
  const [editing, setEditing] = useState<Editing | null>(null);
  const [body, setBody] = useState("");
  const [armed, setArmed] = useState(false);
  const [help, setHelp] = useState(false);
  const fileRefs = useRef<(HTMLElement | null)[]>([]);

  const isViewed = (path: string) => store.viewed.has(`${pull.id}:${path}`);
  const viewedCount = files.filter((f) => isViewed(f.name)).length;

  const focusFile = (i: number) => {
    const next = Math.max(0, Math.min(i, files.length - 1));
    setFileAt(next);
    fileRefs.current[next]?.scrollIntoView({ block: "start", behavior: "smooth" });
  };

  const submit = (verdict: Verdict) => {
    store.submit(pull, verdict, drafts.length);
    toast.success(`${verdictToast[verdict]}: ${slug(pull)}#${pull.number}`, { description: `as @${ME}, at ${pull.headSha}${drafts.length > 0 ? `, with ${drafts.length} line comment${drafts.length === 1 ? "" : "s"}` : ""}` });
    if (!last) onNext();
  };

  // Approve asks for one confirming key and no dialog: the first press
  // arms it, the second sends. Anything else disarms.
  const approve = () => {
    if (done || mine) return;
    if (armed) submit("approve");
    else setArmed(true);
  };
  useEffect(() => {
    if (!armed) return;
    const timer = setTimeout(() => setArmed(false), 4000);
    return () => clearTimeout(timer);
  }, [armed]);

  const startComment = () => {
    if (done) return;
    const file = files[fileAt];
    if (selection) {
      setEditing({ path: selection.path, side: selection.range.endSide ?? selection.range.side ?? "additions", line: selection.range.end });
    } else if (file) {
      toast.info("Select a line first", { description: "Click a line number, or drag across several." });
    }
  };

  const disarmed = (fn: () => void) => () => {
    setArmed(false);
    fn();
  };
  useKeys({
    j: disarmed(onNext),
    k: disarmed(onPrevious),
    n: disarmed(() => focusFile(fileAt + 1)),
    p: disarmed(() => focusFile(fileAt - 1)),
    v: disarmed(() => {
      const file = files[fileAt];
      if (!file) return;
      const marking = !isViewed(file.name);
      store.toggleViewed(pull.id, file.name);
      if (marking) focusFile(fileAt + 1);
    }),
    c: disarmed(startComment),
    a: approve,
    r: disarmed(() => !done && !mine && submit("request_changes")),
    s: disarmed(() => setDiffStyle((s) => (s === "unified" ? "split" : "unified"))),
    o: disarmed(() => window.open(githubURL(pull), "_blank", "noopener,noreferrer")),
    "?": disarmed(() => setHelp(true)),
    Escape: () => {
      setArmed(false);
      setEditing(null);
      setSelection(null);
    },
  });

  const notesFor = (path: string): DiffLineAnnotation<Note>[] => {
    const notes: DiffLineAnnotation<Note>[] = [];
    const threads = new Map<string, ReviewComment[]>();
    for (const c of pull.comments.filter((c) => c.path === path)) {
      const key = `${c.side}:${c.line}`;
      threads.set(key, [...(threads.get(key) ?? []), c]);
    }
    for (const comments of threads.values()) {
      const first = comments[0];
      if (first) notes.push({ side: first.side, lineNumber: first.line, metadata: { kind: "thread", comments } });
    }
    for (const draft of drafts.filter((d) => d.path === path)) {
      notes.push({ side: draft.side, lineNumber: draft.line, metadata: { kind: "draft", draft } });
    }
    if (editing?.path === path) {
      notes.push({ side: editing.side, lineNumber: editing.line, metadata: { kind: "editor" } });
    }
    return notes;
  };

  const renderNote = (annotation: DiffLineAnnotation<Note>) => {
    const note = annotation.metadata;
    if (note.kind === "thread") return <Thread comments={note.comments} />;
    if (note.kind === "draft") return <Draft draft={note.draft} onRemove={() => store.removeDraft(pull.id, note.draft.id)} />;
    return (
      <CommentEditor
        onCancel={() => setEditing(null)}
        onSave={(text) => {
          if (editing) store.addDraft(pull.id, { ...editing, body: text });
          setEditing(null);
          setSelection(null);
        }}
      />
    );
  };

  return (
    <>
      <header className="space-y-2">
        <div className="flex flex-wrap items-center gap-2 font-mono text-xs text-muted-foreground">
          <span>
            {slug(pull)}
            <span className="text-foreground">#{pull.number}</span>
          </span>
          <span>·</span>
          <span>{pull.author}</span>
          {pull.bot ? <Badge variant="outline">bot</Badge> : null}
          <span>·</span>
          <span>
            {pull.head} → {pull.base}
          </span>
          <span>·</span>
          <span>
            head <span className="text-foreground">{pull.headSha}</span>
          </span>
          <span>·</span>
          <Time iso={pull.updatedAt} style="relative" />
          <a href={githubURL(pull)} target="_blank" rel="noopener noreferrer" className="ml-auto inline-flex items-center gap-1 hover:text-foreground">
            GitHub <IconExternalLink aria-hidden="true" className="size-3" />
            <span className="sr-only"> (opens in a new tab)</span>
          </a>
        </div>
        <h1 className="text-lg font-medium">{pull.title}</h1>
        <div className="flex flex-wrap items-center gap-1.5">
          <StateBadge pull={pull} />
          <ChecksBadge checks={pull.checks} />
          <ReviewBadge review={pull.review} />
          {pull.labels.map((l) => (
            <Badge key={l} variant="outline">
              {l}
            </Badge>
          ))}
          <span className="ml-2 text-xs text-muted-foreground">{pull.reason}</span>
        </div>
        {pull.body ? <p className="max-w-3xl text-sm text-muted-foreground">{pull.body}</p> : null}
      </header>

      <div className="grid gap-5 lg:grid-cols-[260px_minmax(0,1fr)]">
        <aside className="space-y-3 lg:sticky lg:top-14 lg:self-start">
          <div className="flex items-center justify-between text-xs text-muted-foreground">
            <span>
              Files <span className="font-mono tabular-nums">{viewedCount}/{files.length}</span> viewed
            </span>
            <Delta additions={pull.additions} deletions={pull.deletions} />
          </div>
          <ul className="overflow-hidden rounded-lg border bg-card">
            {files.map((f, i) => (
              <li key={f.name} className="border-b last:border-b-0">
                <button
                  type="button"
                  onClick={() => focusFile(i)}
                  aria-current={i === fileAt ? "true" : undefined}
                  className={cn("flex w-full items-center gap-2 px-2.5 py-1.5 text-left font-mono text-xs hover:bg-muted", i === fileAt && "bg-muted/60", isViewed(f.name) && "text-muted-foreground")}
                >
                  <span className={cn("size-1.5 shrink-0 rounded-full", isViewed(f.name) ? "bg-success" : "bg-border")} aria-hidden="true" />
                  <span className="truncate [direction:rtl]" title={f.name}>
                    <bdi>{f.name}</bdi>
                  </span>
                </button>
              </li>
            ))}
          </ul>
          <SegmentedControl<DiffStyle> label="Diff layout" value={diffStyle} onValueChange={setDiffStyle} options={[{ value: "unified", label: "Stacked" }, { value: "split", label: "Split" }]} />
          <ReviewPanel
            pull={pull}
            body={body}
            onBody={setBody}
            drafts={drafts.length}
            armed={armed}
            done={done?.verdict}
            mine={mine}
            onApprove={approve}
            onRequestChanges={() => submit("request_changes")}
            onComment={() => submit("comment")}
          />
          <button type="button" onClick={() => setHelp(true)} className="text-xs text-muted-foreground hover:text-foreground">
            <Kbd>?</Kbd> keyboard shortcuts
          </button>
        </aside>

        <div className="min-w-0 space-y-4">
          {files.map((f, i) => (
            <FileCard
              key={f.name}
              file={f}
              refAt={(el) => {
                fileRefs.current[i] = el;
              }}
              active={i === fileAt}
              viewed={isViewed(f.name)}
              onViewed={() => store.toggleViewed(pull.id, f.name)}
              onFocus={() => setFileAt(i)}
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
        </div>
      </div>

      <ShortcutsDialog open={help} onOpenChange={setHelp} />
    </>
  );
}

interface FileCardProps {
  file: FileDiffMetadata;
  active: boolean;
  viewed: boolean;
  onViewed: () => void;
  onFocus: () => void;
  refAt: (el: HTMLElement | null) => void;
  children: React.ReactNode;
}

function FileCard({ file, active, viewed, onViewed, onFocus, refAt, children }: FileCardProps) {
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
      {viewed ? null : children}
    </section>
  );
}

interface PanelProps {
  pull: Pull;
  body: string;
  onBody: (text: string) => void;
  drafts: number;
  armed: boolean;
  done: Verdict | undefined;
  mine: boolean;
  onApprove: () => void;
  onRequestChanges: () => void;
  onComment: () => void;
}

function ReviewPanel({ pull, body, onBody, drafts, armed, done, mine, onApprove, onRequestChanges, onComment }: PanelProps) {
  if (done) {
    return (
      <div className="rounded-lg border bg-card p-3 text-sm">
        <div className="font-medium">{verdictToast[done]}</div>
        <div className="text-xs text-muted-foreground">
          Sent as @{ME} at <span className="font-mono">{pull.headSha}</span>.
        </div>
      </div>
    );
  }
  return (
    <div className="space-y-2 rounded-lg border bg-card p-3">
      <Textarea value={body} onChange={(e) => onBody(e.target.value)} placeholder="Review summary (optional)" rows={3} aria-label="Review summary" />
      <div className="text-xs text-muted-foreground">
        {drafts === 0 ? "No line comments yet." : `${drafts} line comment${drafts === 1 ? "" : "s"} will be sent with the review.`}
      </div>
      {mine ? (
        <p className="text-xs text-muted-foreground">This is your pull request: GitHub does not let you approve it or request changes.</p>
      ) : (
        <>
          <Button className="w-full" variant={armed ? "success" : "default"} onClick={onApprove}>
            {armed ? (
              <>
                Press <Kbd>a</Kbd> again to approve at {pull.headSha}
              </>
            ) : (
              <>
                Approve <Kbd className="border-primary-foreground/40 bg-transparent text-primary-foreground">a</Kbd>
              </>
            )}
          </Button>
          <Button className="w-full" variant="outline" onClick={onRequestChanges}>
            Request changes <Kbd>r</Kbd>
          </Button>
        </>
      )}
      <Button className="w-full" variant="ghost" disabled={drafts === 0 && body.trim() === ""} onClick={onComment}>
        Comment only
      </Button>
      <p className="text-xs text-muted-foreground">
        Sent to GitHub as @{ME}, pinned to <span className="font-mono">{pull.headSha}</span>.
      </p>
    </div>
  );
}

// Comment bodies are text from GitHub: rendered as text, never markup.
function Thread({ comments }: { comments: readonly ReviewComment[] }) {
  return (
    <div className="m-2 max-w-3xl divide-y rounded-md border bg-background font-sans text-sm">
      {comments.map((c) => (
        <div key={c.id} className="space-y-1 px-3 py-2">
          <div className="flex items-center gap-2 text-xs text-muted-foreground">
            <span className="font-mono text-foreground">{c.author}</span>
            <Time iso={c.at} style="relative" />
          </div>
          <p className="whitespace-pre-wrap">{c.body}</p>
        </div>
      ))}
    </div>
  );
}

function Draft({ draft, onRemove }: { draft: DraftComment; onRemove: () => void }) {
  return (
    <div className="m-2 max-w-3xl space-y-1 rounded-md border border-dashed bg-background px-3 py-2 font-sans text-sm">
      <div className="flex items-center gap-2 text-xs text-muted-foreground">
        <span className="font-mono text-foreground">{ME}</span>
        <Badge variant="warning">draft</Badge>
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
  ["a", "Approve (press twice)"],
  ["r", "Request changes"],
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
