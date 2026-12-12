import { EmptyState } from "@donaldgifford/design-system/blocks/empty-state";
import { PageHeader } from "@donaldgifford/design-system/blocks/page-header";
import { Time } from "@donaldgifford/design-system/blocks/time";
import { Badge } from "@donaldgifford/design-system/components/badge";
import { Button } from "@donaldgifford/design-system/components/button";
import { Checkbox } from "@donaldgifford/design-system/components/checkbox";
import { cn } from "@donaldgifford/design-system/lib/utils";
import { Kbd } from "@donaldgifford/design-system/shell/top-bar";
import { IconInbox } from "@tabler/icons-react";
import { Link, useNavigate, useSearch } from "@tanstack/react-router";
import { useEffect, useState } from "react";

import { ChecksBadge, Delta, ReviewBadge, StateBadge } from "../components/badges";
import { useKeys } from "../lib/keys";
import { type Pull, slug, type ViewId, VIEWS } from "../mock/data";
import { useStore } from "../mock/store";

export interface InboxSearch {
  view: ViewId;
}

export function parseInboxSearch(search: Record<string, unknown>): InboxSearch {
  const view = VIEWS.find((v) => v.id === search.view)?.id ?? "needs-review";
  return { view };
}

// InboxView is the landing page: the pull requests of the view chosen in
// the sidebar, each with why it is there.
export function InboxView() {
  const { view } = useSearch({ from: "/shell/" });
  const navigate = useNavigate();
  const store = useStore();
  const rows = store.inView(view);
  const current = VIEWS.find((v) => v.id === view) ?? VIEWS[0];

  const [cursor, setCursor] = useState(0);
  const [selected, setSelected] = useState<ReadonlySet<string>>(new Set());
  // A new view starts at its first row with nothing selected.
  useEffect(() => {
    setCursor(0);
    setSelected(new Set());
  }, [view]);

  const at = rows[Math.min(cursor, rows.length - 1)];
  const toggle = (id: string) =>
    setSelected((s) => {
      const next = new Set(s);
      if (!next.delete(id)) next.add(id);
      return next;
    });
  const open = (pull: Pull, queue?: readonly string[]) =>
    void navigate({ to: "/review", search: { view, at: pull.id, ...(queue && queue.length > 0 ? { only: queue.join(",") } : {}) } });
  const openSelected = () => {
    const queue = rows.filter((r) => selected.has(r.id));
    if (queue[0]) open(queue[0], queue.map((r) => r.id));
  };
  const step = (by: number) => {
    const order = VIEWS.map((v) => v.id);
    const next = order[(order.indexOf(view) + by + order.length) % order.length];
    if (next) void navigate({ to: "/", search: { view: next } });
  };

  useKeys({
    j: () => setCursor((c) => Math.min(c + 1, rows.length - 1)),
    k: () => setCursor((c) => Math.max(c - 1, 0)),
    x: () => at && toggle(at.id),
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
        meta={<span className="font-mono text-xs text-muted-foreground">{rows.length}</span>}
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

      {rows.length === 0 ? (
        <EmptyState icon={IconInbox} title="Nothing here" description={current?.empty} />
      ) : (
        <ul className="overflow-hidden rounded-lg border bg-card">
          {rows.map((p, i) => (
            <InboxRow key={p.id} pull={p} active={p.id === at?.id} selected={selected.has(p.id)} onSelect={() => toggle(p.id)} onHover={() => setCursor(i)} view={view} />
          ))}
        </ul>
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

interface RowProps {
  pull: Pull;
  view: ViewId;
  active: boolean;
  selected: boolean;
  onSelect: () => void;
  onHover: () => void;
}

function InboxRow({ pull, view, active, selected, onSelect, onHover }: RowProps) {
  return (
    <li
      data-active={active || undefined}
      onMouseEnter={onHover}
      className={cn("relative flex items-start gap-3 border-b px-3 py-2.5 last:border-b-0", active && "bg-muted/60", selected && "bg-primary/10")}
    >
      {active ? <span aria-hidden="true" className="absolute inset-y-0 left-0 w-0.5 bg-primary" /> : null}
      <Checkbox className="relative z-10 mt-1" checked={selected} onCheckedChange={onSelect} aria-label={`Select ${slug(pull)}#${pull.number}`} />
      <div className="min-w-0 flex-1 space-y-1">
        <div className="flex items-center gap-2 font-mono text-xs text-muted-foreground">
          <span className="truncate">
            {slug(pull)}
            <span className="text-foreground">#{pull.number}</span>
          </span>
          <span>·</span>
          <span className="truncate">{pull.author}</span>
          {pull.bot ? <Badge variant="outline">bot</Badge> : null}
        </div>
        {/* The title is the row's link, stretched over it; the checkbox sits above. */}
        <Link to="/review" search={{ view, at: pull.id }} className="block truncate text-sm font-medium after:absolute after:inset-0 hover:underline">
          {pull.title}
        </Link>
        <div className="text-xs text-muted-foreground">{pull.reason}</div>
      </div>
      <div className="flex shrink-0 flex-col items-end gap-1.5">
        <div className="flex items-center gap-1.5">
          <StateBadge pull={pull} />
          <ChecksBadge checks={pull.checks} />
          <ReviewBadge review={pull.review} />
        </div>
        <div className="flex items-center gap-3 text-xs text-muted-foreground">
          <Delta additions={pull.additions} deletions={pull.deletions} />
          <span className="font-mono">{pull.files} files</span>
          <Time iso={pull.updatedAt} style="relative" className="font-mono" />
        </div>
      </div>
    </li>
  );
}
