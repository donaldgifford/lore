import { SegmentedControl } from "@donaldgifford/design-system/blocks/segmented-control";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@donaldgifford/design-system/components/select";
import { useRef } from "react";

import { type AuthorKind, type InboxRepository, type Narrow, parseNarrow, useViewRepositories } from "../api/inbox";
import type { ViewId } from "../views/views";

type Author = AuthorKind | "all";

const everyRepository = "";
const nameOf = (r: InboxRepository) => `${r.repository.owner}/${r.repository.name}`;
const sizeOf = (r: InboxRepository, author: Author) => (author === "all" ? r.people + r.bots : r[author]);
const same = (a: string, b: string) => a.toLowerCase() === b.toLowerCase();

// InboxFilters narrows a view by who opened the pull requests and by
// repository. Each filter's numbers are what choosing it would show,
// given the other.
export function InboxFilters({ view, narrow, onChange }: { view: ViewId; narrow: Narrow; onChange: (narrow: Narrow) => void }) {
  const repositories = useViewRepositories(view).data;
  const after = useRef<HTMLDivElement>(null);
  const author: Author = narrow.author ?? "all";
  const chosen = narrow.owner && narrow.repo ? `${narrow.owner}/${narrow.repo}` : everyRepository;

  const within = repositories?.filter((r) => (!narrow.owner || same(r.repository.owner, narrow.owner)) && (!narrow.repo || same(r.repository.name, narrow.repo)));
  const total = (kind: Author) => within?.reduce((n, r) => n + sizeOf(r, kind), 0);
  const option = (value: Author, label: string) => {
    const n = total(value);
    return {
      value,
      label: (
        <>
          {label}
          {/* No number until the API has answered: a 0 would be a claim. */}
          {n === undefined ? null : <span className="ml-1.5 font-mono text-xs text-muted-foreground">{n}</span>}
        </>
      ),
    };
  };

  const offered = (repositories ?? []).filter((r) => sizeOf(r, author) > 0).map((r) => ({ value: nameOf(r), size: sizeOf(r, author) }));
  // The URL's spelling of a name may differ in case from GitHub's, and
  // the chosen repository stays listed when nothing in it is left.
  const current = chosen === everyRepository ? chosen : (offered.find((o) => same(o.value, chosen))?.value ?? chosen);
  const options = current === everyRepository || offered.some((o) => o.value === current) ? offered : [{ value: current, size: 0 }, ...offered];

  return (
    <div className="flex flex-wrap items-center gap-2">
      <SegmentedControl<Author>
        label="Opened by"
        value={author}
        options={[option("all", "All"), option("people", "People"), option("bots", "Bots")]}
        onValueChange={(next) => onChange(parseNarrow({ ...narrow, author: next }))}
      />
      <Select<string>
        value={current}
        onValueChange={(next) => {
          const [owner, repo] = (next ?? everyRepository).split("/");
          onChange(parseNarrow({ owner, repo, author: narrow.author }));
        }}
      >
        <SelectTrigger size="sm" aria-label="Repository" className="max-w-80 text-sm">
          <SelectValue>{(value: string) => value || (narrow.owner ? `Every ${narrow.owner} repository` : "Every repository")}</SelectValue>
        </SelectTrigger>
        {/* Focus goes on to the list, not back to the trigger, where j and k would pick another repository. */}
        <SelectContent align="start" alignItemWithTrigger={false} finalFocus={after}>
          <SelectItem value={everyRepository}>Every repository</SelectItem>
          {options.map((o) => (
            <SelectItem key={o.value} value={o.value}>
              <span>{o.value}</span>
              <span className="ml-2 font-mono text-xs text-muted-foreground">{o.size}</span>
            </SelectItem>
          ))}
        </SelectContent>
      </Select>
      <div ref={after} tabIndex={-1} className="outline-none" />
    </div>
  );
}
