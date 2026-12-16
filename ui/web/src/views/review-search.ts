import { type Narrow, parseNarrow } from "../api/inbox";
import { DEFAULT_VIEW, isViewId, type ViewId } from "./views";

// ReviewSearch carries the inbox's narrowing too: the queue is the list
// the person was looking at.
export interface ReviewSearch extends Narrow {
  view: ViewId;
  // at is the pull request on screen, as owner/repo/number.
  at?: string | undefined;
  // only makes the queue an explicit list of pull requests, the
  // selection made in the inbox, instead of a whole view.
  only?: string | undefined;
  // file, line and side open the pull request at a line of its diff:
  // where a comment on the thread page was made.
  file?: string | undefined;
  line?: number | undefined;
  side?: "LEFT" | "RIGHT" | undefined;
  // back is the search page the queue was made from, as its path and
  // query: the way back goes there instead of to the inbox.
  back?: string | undefined;
}

// isSearchBack is whether back is a search page of this app: nothing
// else is followed.
export function isSearchBack(back: unknown): back is string {
  return typeof back === "string" && (back === "/search" || back.startsWith("/search?"));
}

export function parseReviewSearch(search: Record<string, unknown>): ReviewSearch {
  return {
    view: isViewId(search.view) ? search.view : DEFAULT_VIEW,
    at: typeof search.at === "string" ? search.at : undefined,
    only: typeof search.only === "string" ? search.only : undefined,
    file: typeof search.file === "string" ? search.file : undefined,
    line: typeof search.line === "number" && Number.isInteger(search.line) && search.line > 0 ? search.line : undefined,
    side: search.side === "LEFT" || search.side === "RIGHT" ? search.side : undefined,
    back: isSearchBack(search.back) ? search.back : undefined,
    ...parseNarrow(search),
  };
}
