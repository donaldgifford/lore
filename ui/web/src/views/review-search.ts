import { DEFAULT_VIEW, isViewId, type ViewId } from "./views";

export interface ReviewSearch {
  view: ViewId;
  // at is the pull request on screen, as owner/repo/number.
  at?: string | undefined;
  // only makes the queue an explicit list of pull requests, the
  // selection made in the inbox, instead of a whole view.
  only?: string | undefined;
}

export function parseReviewSearch(search: Record<string, unknown>): ReviewSearch {
  return {
    view: isViewId(search.view) ? search.view : DEFAULT_VIEW,
    at: typeof search.at === "string" ? search.at : undefined,
    only: typeof search.only === "string" ? search.only : undefined,
  };
}
