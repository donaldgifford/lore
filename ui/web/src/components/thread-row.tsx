import { Time } from "@donaldgifford/design-system/blocks/time";
import { Badge } from "@donaldgifford/design-system/components/badge";
import { Checkbox } from "@donaldgifford/design-system/components/checkbox";
import { cn } from "@donaldgifford/design-system/lib/utils";
import type { ReactNode } from "react";

import type { Schemas } from "../api/client";
import { ChecksBadge, Delta, ReviewBadge, StateBadge } from "./badges";

// ThreadRowData is what a row shows: an inbox row's fields, which a
// search's thread hit carries too. Without a kind it is a pull request.
export type ThreadRowData = Pick<
  Schemas["InboxRow"],
  "repository" | "number" | "title" | "author" | "state" | "draft" | "checks" | "review_decision" | "additions" | "deletions" | "changed_files" | "last_activity_at"
> & { kind?: "pull" | "issue" };

// titleClass is the row's link: stretched over the row, so that the
// whole row opens it, under the checkbox and the repository's names.
export const titleClass = "block truncate text-sm font-medium after:absolute after:inset-0 hover:underline";

export interface ThreadRowProps {
  row: ThreadRowData;
  active: boolean;
  selected: boolean;
  onSelect: () => void;
  onHover: () => void;
  // title is the row's link, given titleClass.
  title: (className: string) => ReactNode;
  // repo draws the account and repository names; each may be a link.
  repo: (owner: string, name: string) => ReactNode;
  // detail is the line under the title: why it is in a view, or what
  // matched.
  detail: ReactNode;
}

// ThreadRow is one issue or pull request in a list: the inbox's views
// and the search page draw the same row. An issue has no checks, review
// or size, so it shows none.
export function ThreadRow({ row, active, selected, onSelect, onHover, title, repo, detail }: ThreadRowProps) {
  const { owner, name } = row.repository;
  const issue = row.kind === "issue";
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
          {/* The names sit above the row's link. */}
          <span className="relative z-10 truncate">
            {repo(owner, name)}
            <span className="text-foreground">#{row.number}</span>
          </span>
          <span>·</span>
          <span className="truncate">{row.author.login}</span>
          {row.author.bot ? <Badge variant="outline">bot</Badge> : null}
        </div>
        {title(titleClass)}
        <div className="text-xs text-muted-foreground">{detail}</div>
      </div>
      <div className="flex shrink-0 flex-col items-end gap-1.5">
        <div className="flex items-center gap-1.5">
          {issue ? <Badge variant="outline">issue</Badge> : null}
          <StateBadge pull={row} />
          {issue ? null : (
            <>
              <ChecksBadge checks={row.checks} />
              <ReviewBadge review={row.review_decision} />
            </>
          )}
        </div>
        <div className="flex items-center gap-3 text-xs text-muted-foreground">
          {issue ? null : (
            <>
              <Delta additions={row.additions} deletions={row.deletions} />
              <span className="font-mono">{row.changed_files} files</span>
            </>
          )}
          <Time iso={row.last_activity_at} style="relative" className="font-mono" />
        </div>
      </div>
    </li>
  );
}
