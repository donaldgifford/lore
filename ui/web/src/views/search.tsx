import { EmptyState } from "@donaldgifford/design-system/blocks/empty-state";
import { PageHeader } from "@donaldgifford/design-system/blocks/page-header";
import { SegmentedControl } from "@donaldgifford/design-system/blocks/segmented-control";
import { Time } from "@donaldgifford/design-system/blocks/time";
import { Badge } from "@donaldgifford/design-system/components/badge";
import { Button } from "@donaldgifford/design-system/components/button";
import { Input } from "@donaldgifford/design-system/components/input";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@donaldgifford/design-system/components/select";
import { Skeleton } from "@donaldgifford/design-system/components/skeleton";
import { Tabs, TabsList, TabsTrigger } from "@donaldgifford/design-system/components/tabs";
import { isApiError } from "@donaldgifford/design-system/lib/errors";
import { cn } from "@donaldgifford/design-system/lib/utils";
import { RouteErrorLayout } from "@donaldgifford/design-system/shell/route-error";
import { Kbd } from "@donaldgifford/design-system/shell/top-bar";
import { IconCloudOff, IconSearch, IconSearchOff } from "@tabler/icons-react";
import { Link, useLocation, useNavigate, useSearch } from "@tanstack/react-router";
import { type FormEvent, useEffect, useRef, useState } from "react";

import { rowId } from "../api/inbox";
import { useMeta } from "../api/meta";
import {
  type CommentHit,
  loadSearchQueue,
  maxHits,
  maxQueryBytes,
  openPulls,
  parseSearchPage,
  type PageSearch,
  type SearchIn,
  type SearchResult,
  type SearchSort,
  type Segment,
  searchParams,
  type ThreadHit,
  useSearchResults,
} from "../api/search";
import { StateBadge } from "../components/badges";
import { ThreadRow, titleClass } from "../components/thread-row";
import { useKeys } from "../lib/keys";
import { maxQueue } from "../review/queue";
import { type Bots, botsOf, hasTerm, PREFIXES, term, toggleTerm, withBots } from "../search/query";
import { DEFAULT_VIEW } from "./views";

export { validatePageSearch } from "../api/search";

// SEARCH_BOX is the query box's id: the shell's shortcut focuses it.
export const SEARCH_BOX = "search-box";

// typingDelayMs is how long the box waits after a key before it
// searches.
const typingDelayMs = 250;

const TABS: readonly { id: SearchIn; label: string; total: (r: SearchResult) => number }[] = [
  { id: "threads", label: "Issues and pull requests", total: (r) => r.threads_total },
  { id: "comments", label: "Comments", total: (r) => r.comments_total },
];

const SORTS: Record<SearchSort, string> = { relevance: "Best match", updated: "Recently updated", created: "Newest" };

const threadParams = (h: { repository: { owner: string; name: string }; number: number }) => ({
  owner: h.repository.owner,
  repo: h.repository.name,
  number: String(h.number),
});

// SearchView is the search page: the box, the two lists with their
// totals, and the facets beside them. Everything it shows follows from
// its URL.
export function SearchView() {
  const page = parseSearchPage(useSearch({ from: "/shell/search" }));
  const here = useLocation({ select: (l) => l.href });
  const navigate = useNavigate();
  const meta = useMeta();
  const query = useSearchResults(page);
  const go = (next: Partial<PageSearch>, replace = false) => void navigate({ to: "/search", search: searchParams({ ...page, ...next }), replace });

  const first = query.data?.pages[0];
  // While the next search loads the last one stays, in its own tab.
  const shownIn = first?.in ?? page.in;
  const threads: readonly ThreadHit[] = shownIn === "threads" ? (query.data?.pages.flatMap((p) => p.threads ?? []) ?? []) : [];
  const comments: readonly CommentHit[] = shownIn === "comments" ? (query.data?.pages.flatMap((p) => p.comments ?? []) ?? []) : [];
  const hits = shownIn === "threads" ? threads.length : comments.length;

  const [cursor, setCursor] = useState(0);
  const [selected, setSelected] = useState<ReadonlySet<string>>(new Set());
  useEffect(() => {
    setCursor(0);
    setSelected(new Set());
  }, [page.q, page.in, page.sort]);
  const at = Math.min(cursor, hits - 1);

  const toggle = (id: string) =>
    setSelected((s) => {
      const next = new Set(s);
      if (!next.delete(id)) next.add(id);
      return next;
    });
  const openHit = (i: number) => {
    const t = threads[i];
    const c = comments[i];
    if (t) void navigate({ to: "/t/$owner/$repo/$number", params: threadParams(t) });
    else if (c) void navigate({ to: "/t/$owner/$repo/$number", params: threadParams(c), hash: c.id });
  };
  const review = (ids: readonly string[]) => {
    const queue = ids.slice(0, maxQueue);
    if (queue[0]) void navigate({ to: "/review", search: { view: DEFAULT_VIEW, at: queue[0], only: queue.join(","), back: here } });
  };
  const chosen = openPulls(threads.filter((t) => selected.has(rowId(t))));
  const [queueing, setQueueing] = useState(false);
  const reviewAll = () => {
    setQueueing(true);
    loadSearchQueue(page)
      .then(review)
      .catch(() => {})
      .finally(() => setQueueing(false));
  };
  const switchTab = (by: number) => {
    const i = TABS.findIndex((t) => t.id === page.in);
    const next = TABS[(i + by + TABS.length) % TABS.length];
    if (next) go({ in: next.id });
  };

  useKeys({
    j: () => setCursor((c) => Math.min(c + 1, hits - 1)),
    k: () => setCursor((c) => Math.max(c - 1, 0)),
    x: () => {
      const t = threads[at];
      if (t) toggle(rowId(t));
    },
    Enter: () => (selected.size > 0 ? review(chosen) : openHit(at)),
    o: () => openHit(at),
    "]": () => switchTab(1),
    "[": () => switchTab(-1),
    Escape: () => setSelected(new Set()),
  });

  if (meta.data?.search === false) {
    return <EmptyState icon={IconSearchOff} title="Search is off" description="This lore has no search index. The inbox and the thread pages still work." />;
  }

  const total = first ? (TABS.find((t) => t.id === shownIn)?.total(first) ?? 0) : 0;
  const openFound = openPulls(threads).length;

  return (
    <section aria-label="Search" className="min-w-0 space-y-3">
      <PageHeader
        title="Search"
        actions={
          selected.size > 0 ? (
            <>
              <span className="text-xs text-muted-foreground">{selected.size} selected</span>
              <Button size="sm" disabled={chosen.length === 0} onClick={() => review(chosen)}>
                Review {chosen.length} open <Kbd>↵</Kbd>
              </Button>
              <Button size="sm" variant="ghost" onClick={() => setSelected(new Set())}>
                Clear <Kbd>esc</Kbd>
              </Button>
            </>
          ) : shownIn === "threads" && openFound > 0 ? (
            <Button size="sm" variant="outline" disabled={queueing} onClick={reviewAll}>
              Review these
            </Button>
          ) : undefined
        }
      />

      <QueryBox q={page.q} onChange={(q, replace) => go({ q }, replace)} />

      {page.q.trim() === "" ? (
        <Prefixes onPick={(q) => go({ q })} />
      ) : (
        <div className="flex flex-col gap-4 lg:flex-row">
          <div className="min-w-0 flex-1 space-y-3">
            <div className="flex flex-wrap items-center gap-2">
              <Tabs value={page.in} onValueChange={(v: SearchIn) => go({ in: v })}>
                <TabsList>
                  {TABS.map((t) => (
                    <TabsTrigger key={t.id} value={t.id}>
                      {t.label}
                      {first ? <span className="ml-1.5 font-mono text-xs text-muted-foreground">{t.total(first).toLocaleString()}</span> : null}
                    </TabsTrigger>
                  ))}
                </TabsList>
              </Tabs>
              <Select<SearchSort> value={page.sort} onValueChange={(v) => v && go({ sort: v })}>
                <SelectTrigger size="sm" aria-label="Order" className="ml-auto text-sm">
                  <SelectValue>{(v: SearchSort) => SORTS[v]}</SelectValue>
                </SelectTrigger>
                <SelectContent align="end" alignItemWithTrigger={false}>
                  {(Object.keys(SORTS) as SearchSort[]).map((s) => (
                    <SelectItem key={s} value={s}>
                      {SORTS[s]}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </div>

            {query.isError && !first ? (
              <Refused error={query.error} onRetry={() => void query.refetch()} />
            ) : !first ? (
              <Loading />
            ) : hits === 0 ? (
              <EmptyState icon={IconSearch} title="Nothing found" description={`Nothing in ${shownIn === "threads" ? "issues and pull requests" : "comments"} matches “${page.q.trim()}”.`} />
            ) : (
              <div className={cn("space-y-3", query.isPlaceholderData && "opacity-60")} aria-busy={query.isFetching || undefined}>
                {total > maxHits ? (
                  <p role="note" className="text-xs text-muted-foreground">
                    {total.toLocaleString()} found. Only the first {maxHits.toLocaleString()} can be paged through: add to the search to narrow it.
                  </p>
                ) : null}
                <ul className="overflow-hidden rounded-lg border bg-card">
                  {shownIn === "threads"
                    ? threads.map((t, i) => {
                        const id = rowId(t);
                        return <ThreadHitItem key={id} hit={t} active={i === at} selected={selected.has(id)} onSelect={() => toggle(id)} onHover={() => setCursor(i)} />;
                      })
                    : comments.map((c, i) => <CommentHitItem key={`${rowId(c)}#${c.id}#${i}`} hit={c} active={i === at} onHover={() => setCursor(i)} />)}
                </ul>
                {query.hasNextPage ? (
                  <Button size="sm" variant="outline" disabled={query.isFetchingNextPage} onClick={() => void query.fetchNextPage()}>
                    {query.isFetchingNextPage ? "Loading" : "Load more"}
                  </Button>
                ) : null}
              </div>
            )}
          </div>
          {first ? <FacetPanel q={page.q} facets={first.facets} onChange={(q) => go({ q })} /> : null}
        </div>
      )}

      <p className="flex flex-wrap items-center gap-x-3 gap-y-1 text-xs text-muted-foreground">
        <span>
          <Kbd>/</Kbd> search
        </span>
        <span>
          <Kbd>j</Kbd> <Kbd>k</Kbd> move
        </span>
        <span>
          <Kbd>↵</Kbd> open
        </span>
        <span>
          <Kbd>x</Kbd> select
        </span>
        <span>
          <Kbd>[</Kbd> <Kbd>]</Kbd> change tab
        </span>
      </p>
    </section>
  );
}

// QueryBox is the query as it is typed. It searches a moment after the
// last key, at once on Enter, and Escape leaves it for the list's keys.
function QueryBox({ q, onChange }: { q: string; onChange: (q: string, replace: boolean) => void }) {
  const [text, setText] = useState(q);
  const box = useRef<HTMLInputElement>(null);
  // The URL changes the box too: a facet, a link, going back.
  useEffect(() => setText(q), [q]);
  useEffect(() => {
    if (text === q) return;
    const t = setTimeout(() => onChange(text, true), typingDelayMs);
    return () => clearTimeout(t);
    // onChange is a new function each render and does the same thing.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [text]);
  // An empty page is for typing.
  useEffect(() => {
    if (q === "") box.current?.focus();
    // Only as the page opens.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);
  const submit = (e: FormEvent) => {
    e.preventDefault();
    if (text !== q) onChange(text, true);
    box.current?.blur();
  };
  return (
    <form role="search" onSubmit={submit}>
      <Input
        ref={box}
        id={SEARCH_BOX}
        type="search"
        aria-label="Search"
        placeholder="Search issues, pull requests and comments"
        autoComplete="off"
        spellCheck={false}
        maxLength={maxQueryBytes}
        value={text}
        onChange={(e) => setText(e.target.value)}
        onKeyDown={(e) => {
          if (e.key === "Escape") e.currentTarget.blur();
        }}
      />
    </form>
  );
}

// Prefixes is the page before anything is typed: what a search can say.
function Prefixes({ onPick }: { onPick: (q: string) => void }) {
  return (
    <div className="space-y-2">
      <p className="text-sm text-muted-foreground">Words find issues, pull requests and comments. Narrow with these, and put - in front of one to leave its matches out.</p>
      <dl className="grid gap-x-4 gap-y-1.5 text-sm sm:grid-cols-[max-content_1fr_max-content]">
        {PREFIXES.map((p) => (
          <div key={p.prefix} className="contents">
            <dt className="font-mono">{p.prefix}</dt>
            <dd className="text-muted-foreground">{p.says}</dd>
            <dd>
              <button type="button" className="font-mono text-xs text-primary hover:underline" onClick={() => onPick(p.example)}>
                {p.example}
              </button>
            </dd>
          </div>
        ))}
      </dl>
    </div>
  );
}

function Loading() {
  return (
    <ul role="status" aria-label="Loading" className="overflow-hidden rounded-lg border bg-card">
      {[0, 1, 2].map((i) => (
        <li key={i} className="space-y-2 border-b px-3 py-3 last:border-b-0">
          <Skeleton className="h-3 w-40" />
          <Skeleton className="h-4 w-2/3" />
          <Skeleton className="h-3 w-52" />
        </li>
      ))}
    </ul>
  );
}

// Refused says why a search has no results: a query the API would not
// read, with its reason, search being away or off, or another failure.
function Refused({ error, onRetry }: { error: Error; onRetry: () => void }) {
  if (isApiError(error) && error.status === 400) {
    return <EmptyState icon={IconSearchOff} title="lore could not read that search" description={error.message} />;
  }
  if (isApiError(error) && error.status === 501) {
    return <EmptyState icon={IconSearchOff} title="Search is off" description="This lore has no search index." />;
  }
  if (isApiError(error) && error.status === 503) {
    return (
      <EmptyState
        icon={IconCloudOff}
        title="Search is unavailable"
        description="The search index did not answer, or is still being built. The inbox and the thread pages still work."
        action={
          <Button size="sm" variant="outline" onClick={onRetry}>
            Try again
          </Button>
        }
      />
    );
  }
  return (
    <RouteErrorLayout
      title="The search did not load"
      message={error.message}
      {...(isApiError(error) ? { status: error.status, requestId: error.requestId } : {})}
      onRetry={onRetry}
    />
  );
}

// Segments draws a snippet as text, its matches marked. Nothing from a
// hit is ever HTML: each segment is a text node.
export function Segments({ segments }: { segments: readonly Segment[] }) {
  return (
    <>
      {segments.map((s, i) =>
        s.mark ? (
          // The pieces of one snippet, never reordered.
          <mark key={i} className="rounded-xs bg-primary/20 text-inherit">
            {s.text}
          </mark>
        ) : (
          s.text
        ),
      )}
    </>
  );
}

interface ThreadHitProps {
  hit: ThreadHit;
  active: boolean;
  selected: boolean;
  onSelect: () => void;
  onHover: () => void;
}

function ThreadHitItem({ hit, ...rest }: ThreadHitProps) {
  return (
    <ThreadRow
      row={hit}
      {...rest}
      repo={(owner, name) => `${owner}/${name}`}
      title={(className) => (
        <Link to="/t/$owner/$repo/$number" params={threadParams(hit)} className={className}>
          <Segments segments={hit.title_segments.length > 0 ? hit.title_segments : [{ text: hit.title, mark: false }]} />
        </Link>
      )}
      detail={
        hit.named ? (
          <Badge variant="outline">named in the search</Badge>
        ) : hit.snippet.length > 0 ? (
          <span className="line-clamp-2">
            <Segments segments={hit.snippet} />
          </span>
        ) : null
      }
    />
  );
}

function CommentHitItem({ hit, active, onHover }: { hit: CommentHit; active: boolean; onHover: () => void }) {
  return (
    <li
      data-active={active || undefined}
      onMouseEnter={onHover}
      className={cn("relative space-y-1 border-b px-3 py-2.5 last:border-b-0", active && "bg-muted/60")}
    >
      {active ? <span aria-hidden="true" className="absolute inset-y-0 left-0 w-0.5 bg-primary" /> : null}
      <div className="flex items-center gap-2 font-mono text-xs text-muted-foreground">
        <span className="truncate">
          {hit.repository.owner}/{hit.repository.name}
          <span className="text-foreground">#{hit.number}</span>
        </span>
        <span>·</span>
        <span className="truncate">{hit.author.login}</span>
        {hit.author.bot ? <Badge variant="outline">bot</Badge> : null}
        <Time iso={hit.created_at} style="relative" className="ml-auto shrink-0" />
      </div>
      <div className="flex items-center gap-2">
        <Link to="/t/$owner/$repo/$number" params={threadParams(hit)} hash={hit.id} className={cn(titleClass, "min-w-0 flex-1")}>
          {hit.thread_title}
        </Link>
        {hit.thread_kind === "issue" ? <Badge variant="outline">issue</Badge> : null}
        <StateBadge pull={{ state: hit.thread_state, draft: false }} />
      </div>
      <p className="line-clamp-3 text-sm text-muted-foreground">
        <Segments segments={hit.snippet} />
      </p>
    </li>
  );
}

const KIND_TERMS: Record<string, string> = { pull: "is:pr", issue: "is:issue" };
const KIND_LABELS: Record<string, string> = { pull: "Pull requests", issue: "Issues" };

// FacetPanel narrows by a click: each choice edits the query's text.
function FacetPanel({ q, facets, onChange }: { q: string; facets: SearchResult["facets"]; onChange: (q: string) => void }) {
  const count = (v: string) => facets.bot.find((f) => f.value === v)?.count;
  const people = count("false");
  const bots = count("true");
  const opt = (value: Bots, label: string, n: number | undefined) => ({
    value,
    label: (
      <>
        {label}
        {n === undefined ? null : <span className="ml-1.5 font-mono text-xs text-muted-foreground">{n}</span>}
      </>
    ),
  });
  const groups: { label: string; items: { term: string; label: string; count: number }[] }[] = [
    { label: "Kind", items: facets.kind.map((f) => ({ term: KIND_TERMS[f.value] ?? term("is", f.value), label: KIND_LABELS[f.value] ?? f.value, count: f.count })) },
    { label: "State", items: facets.state.map((f) => ({ term: term("is", f.value), label: f.value, count: f.count })) },
    {
      label: "Repository",
      items: facets.repository.map((f) => ({ term: term("repo", `${f.repository.owner}/${f.repository.name}`), label: `${f.repository.owner}/${f.repository.name}`, count: f.count })),
    },
    { label: "Author", items: facets.author.map((f) => ({ term: term("author", f.value), label: f.value, count: f.count })) },
    { label: "Label", items: facets.label.map((f) => ({ term: term("label", f.value), label: f.value, count: f.count })) },
  ];
  return (
    <aside aria-label="Narrow the search" className="space-y-4 lg:w-64 lg:shrink-0">
      <SegmentedControl<Bots>
        label="Opened by"
        value={botsOf(q)}
        options={[opt("all", "All", people === undefined && bots === undefined ? undefined : (people ?? 0) + (bots ?? 0)), opt("people", "People", people ?? 0), opt("bots", "Bots", bots ?? 0)]}
        onValueChange={(b) => onChange(withBots(q, b))}
      />
      {groups
        .filter((g) => g.items.length > 0)
        .map((g) => (
          <div key={g.label} className="space-y-1">
            <h2 className="text-xs font-medium text-muted-foreground">{g.label}</h2>
            <ul className="space-y-0.5">
              {g.items.map((item) => {
                const on = hasTerm(q, item.term);
                return (
                  <li key={item.term}>
                    <button
                      type="button"
                      aria-pressed={on}
                      title={item.term}
                      onClick={() => onChange(toggleTerm(q, item.term))}
                      className={cn("flex w-full items-center gap-2 rounded-md px-2 py-1 text-left text-sm hover:bg-muted", on && "bg-primary/10 font-medium")}
                    >
                      <span className="min-w-0 flex-1 truncate">{item.label}</span>
                      <span className="font-mono text-xs text-muted-foreground">{item.count}</span>
                    </button>
                  </li>
                );
              })}
            </ul>
          </div>
        ))}
    </aside>
  );
}
