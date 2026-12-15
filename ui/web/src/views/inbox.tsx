import { EmptyState } from "@donaldgifford/design-system/blocks/empty-state";
import { PageHeader } from "@donaldgifford/design-system/blocks/page-header";
import { Time } from "@donaldgifford/design-system/blocks/time";
import { Badge } from "@donaldgifford/design-system/components/badge";
import { Button } from "@donaldgifford/design-system/components/button";
import { Checkbox } from "@donaldgifford/design-system/components/checkbox";
import { Skeleton } from "@donaldgifford/design-system/components/skeleton";
import { isApiError } from "@donaldgifford/design-system/lib/errors";
import { cn } from "@donaldgifford/design-system/lib/utils";
import { RouteErrorLayout } from "@donaldgifford/design-system/shell/route-error";
import { Kbd } from "@donaldgifford/design-system/shell/top-bar";
import { IconInbox } from "@tabler/icons-react";
import { Link, useNavigate, useSearch } from "@tanstack/react-router";
import { useEffect, useState } from "react";

import { type InboxRow, type Narrow, parseNarrow, rowId, useInboxView } from "../api/inbox";
import { ChecksBadge, Delta, ReviewBadge, StateBadge } from "../components/badges";
import { InboxFilters } from "../components/inbox-filters";
import { useKeys } from "../lib/keys";
import { DEFAULT_VIEW, isViewId, type ViewId, VIEWS } from "./views";

export interface InboxSearch extends Narrow {
  view: ViewId;
}

// parseInboxSearch reads the view and the narrowing from the URL. An
// unknown view is the first one.
export function parseInboxSearch(search: Record<string, unknown>): InboxSearch {
  return { view: isViewId(search.view) ? search.view : DEFAULT_VIEW, ...parseNarrow(search) };
}

// InboxView is the landing page: the pull requests of the view chosen in
// the sidebar, each with why it is there.
export function InboxView() {
  const { view, owner, repo, author } = useSearch({ from: "/shell/" });
  const narrow = parseNarrow({ owner, repo, author });
  const navigate = useNavigate();
  const query = useInboxView(view, narrow);
  const rows: readonly InboxRow[] = query.data?.pages.flatMap((p) => p.items) ?? [];
  const current = VIEWS.find((v) => v.id === view) ?? VIEWS[0];

  const [cursor, setCursor] = useState(0);
  const [selected, setSelected] = useState<ReadonlySet<string>>(new Set());
  // A new view or narrowing starts at its first row with nothing selected.
  useEffect(() => {
    setCursor(0);
    setSelected(new Set());
  }, [view, owner, repo, author]);

  const at = rows[Math.min(cursor, rows.length - 1)];
  const toggle = (id: string) =>
    setSelected((s) => {
      const next = new Set(s);
      if (!next.delete(id)) next.add(id);
      return next;
    });
  const open = (row: InboxRow, queue?: readonly string[]) =>
    void navigate({ to: "/review", search: { view, ...narrow, at: rowId(row), ...(queue && queue.length > 0 ? { only: queue.join(",") } : {}) } });
  const openSelected = () => {
    const queue = rows.filter((r) => selected.has(rowId(r)));
    if (queue[0]) open(queue[0], queue.map(rowId));
  };
  const step = (by: number) => {
    const order = VIEWS.map((v) => v.id);
    const next = order[(order.indexOf(view) + by + order.length) % order.length];
    if (next) void navigate({ to: "/", search: { view: next, ...narrow } });
  };

  useKeys({
    j: () => setCursor((c) => Math.min(c + 1, rows.length - 1)),
    k: () => setCursor((c) => Math.max(c - 1, 0)),
    x: () => at && toggle(rowId(at)),
    Enter: () => (selected.size > 0 ? openSelected() : at && open(at)),
    o: () => at && open(at),
    "]": () => step(1),
    "[": () => step(-1),
    Escape: () => setSelected(new Set()),
  });

  return (
    <section aria-label={current?.label} className="min-w-0 space-y-3">
      <PageHeader
        title={current?.label}
        meta={
          <span className="flex items-center gap-2 font-mono text-xs text-muted-foreground">
            {query.isPending ? null : (
              <span>
                {rows.length}
                {query.hasNextPage ? "+" : ""}
              </span>
            )}
            {owner ? <Narrowed view={view} narrow={narrow} /> : null}
          </span>
        }
        actions={
          selected.size > 0 ? (
            <>
              <span className="text-xs text-muted-foreground">{selected.size} selected</span>
              <Button size="sm" onClick={openSelected}>
                Review selected <Kbd>↵</Kbd>
              </Button>
              <Button size="sm" variant="ghost" onClick={() => setSelected(new Set())}>
                Clear <Kbd>esc</Kbd>
              </Button>
            </>
          ) : rows.length > 0 ? (
            <Button size="sm" variant="outline" onClick={() => rows[0] && open(rows[0])}>
              Review all {rows.length}
            </Button>
          ) : undefined
        }
      />

      <InboxFilters view={view} narrow={narrow} onChange={(n) => void navigate({ to: "/", search: { view, ...n } })} />

      {query.isPending ? (
        <ul role="status" aria-label="Loading" className="overflow-hidden rounded-lg border bg-card">
          {[0, 1, 2].map((i) => (
            <li key={i} className="space-y-2 border-b px-3 py-3 last:border-b-0">
              <Skeleton className="h-3 w-40" />
              <Skeleton className="h-4 w-2/3" />
              <Skeleton className="h-3 w-52" />
            </li>
          ))}
        </ul>
      ) : query.isError && rows.length === 0 ? (
        <RouteErrorLayout
          title={isApiError(query.error) ? (query.error.reason ?? "The inbox did not load") : "The inbox did not load"}
          message={query.error.message}
          {...(isApiError(query.error) ? { status: query.error.status, requestId: query.error.requestId } : {})}
          onRetry={() => void query.refetch()}
        />
      ) : rows.length === 0 ? (
        <EmptyState icon={IconInbox} title="Nothing here" description={owner || author ? `${current?.empty} Narrowed to ${narrowedTo(narrow)}.` : current?.empty} />
      ) : (
        <>
          <ul className="overflow-hidden rounded-lg border bg-card">
            {rows.map((r, i) => {
              const id = rowId(r);
              return <InboxRowItem key={id} row={r} active={at !== undefined && id === rowId(at)} selected={selected.has(id)} onSelect={() => toggle(id)} onHover={() => setCursor(i)} view={view} narrow={narrow} />;
            })}
          </ul>
          {query.hasNextPage ? (
            <Button size="sm" variant="outline" disabled={query.isFetchingNextPage} onClick={() => void query.fetchNextPage()}>
              {query.isFetchingNextPage ? "Loading" : "Load more"}
            </Button>
          ) : null}
        </>
      )}

      <p className="flex flex-wrap items-center gap-x-3 gap-y-1 text-xs text-muted-foreground">
        <span><Kbd>j</Kbd> <Kbd>k</Kbd> move</span>
        <span><Kbd>↵</Kbd> review</span>
        <span><Kbd>x</Kbd> select</span>
        <span><Kbd>[</Kbd> <Kbd>]</Kbd> change view</span>
      </p>
    </section>
  );
}

const narrowLabel = (n: Narrow) => (n.repo ? `${n.owner}/${n.repo}` : `${n.owner}`);

// narrowedTo is the whole narrowing in words.
function narrowedTo(n: Narrow): string {
  const who = n.author === "bots" ? "pull requests from bots" : "pull requests from people";
  if (!n.author) return narrowLabel(n);
  return n.owner ? `${who} in ${narrowLabel(n)}` : who;
}

// Narrowed says which repositories the view is narrowed to, and is the
// way back to all of them.
function Narrowed({ view, narrow }: { view: ViewId; narrow: Narrow }) {
  return (
    <Badge variant="outline" render={<Link to="/" search={{ view, ...parseNarrow({ author: narrow.author }) }} aria-label={`Showing ${narrowLabel(narrow)} only. Show every repository`} />}>
      {narrowLabel(narrow)} ×
    </Badge>
  );
}

interface RowProps {
  row: InboxRow;
  view: ViewId;
  narrow: Narrow;
  active: boolean;
  selected: boolean;
  onSelect: () => void;
  onHover: () => void;
}

function InboxRowItem({ row, view, narrow, active, selected, onSelect, onHover }: RowProps) {
  const { owner, name } = row.repository;
  const narrowTo = (o: string, r?: string) => parseNarrow({ owner: o, repo: r, author: narrow.author });
  return (
    <li
      data-active={active || undefined}
      onMouseEnter={onHover}
      className={cn("relative flex items-start gap-3 border-b px-3 py-2.5 last:border-b-0", active && "bg-muted/60", selected && "bg-primary/10")}
    >
      {active ? <span aria-hidden="true" className="absolute inset-y-0 left-0 w-0.5 bg-primary" /> : null}
      <Checkbox className="relative z-10 mt-1" checked={selected} onCheckedChange={onSelect} aria-label={`Select ${owner}/${name}#${row.number}`} />
      <div className="min-w-0 flex-1 space-y-1">
        <div className="flex items-center gap-2 font-mono text-xs text-muted-foreground">
          {/* The names narrow the inbox; they sit above the row's link. */}
          <span className="relative z-10 truncate">
            <Link to="/" search={{ view, ...narrowTo(owner) }} className="hover:underline" aria-label={`Only ${owner}`}>
              {owner}
            </Link>
            /
            <Link to="/" search={{ view, ...narrowTo(owner, name) }} className="hover:underline" aria-label={`Only ${owner}/${name}`}>
              {name}
            </Link>
            <span className="text-foreground">#{row.number}</span>
          </span>
          <span>·</span>
          <span className="truncate">{row.author.login}</span>
          {row.author.bot ? <Badge variant="outline">bot</Badge> : null}
        </div>
        {/* The title is the row's link, stretched over it; the checkbox sits above. */}
        <Link to="/review" search={{ view, ...narrow, at: rowId(row) }} className="block truncate text-sm font-medium after:absolute after:inset-0 hover:underline">
          {row.title}
        </Link>
        <div className="text-xs text-muted-foreground">{row.reason}</div>
      </div>
      <div className="flex shrink-0 flex-col items-end gap-1.5">
        <div className="flex items-center gap-1.5">
          <StateBadge pull={row} />
          <ChecksBadge checks={row.checks} />
          <ReviewBadge review={row.review_decision} />
        </div>
        <div className="flex items-center gap-3 text-xs text-muted-foreground">
          <Delta additions={row.additions} deletions={row.deletions} />
          <span className="font-mono">{row.changed_files} files</span>
          <Time iso={row.last_activity_at} style="relative" className="font-mono" />
        </div>
      </div>
    </li>
  );
}
