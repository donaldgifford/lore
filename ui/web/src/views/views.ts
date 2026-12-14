// The inbox's views, as the API names them (api/openapi.yaml, ViewID)
// and in the order the sidebar shows them. "Assigned and mentioned"
// waits for issues (IMPL-0001 OQ10).
export type ViewId = "needs-review" | "changed-since" | "mine-attention" | "mine-waiting" | "mine-ready" | "mine-drafts" | "done";

export interface View {
  id: ViewId;
  label: string;
  group: "Review" | "Mine" | "Other";
  empty: string;
}

export const VIEWS: readonly View[] = [
  { id: "needs-review", label: "Needs my review", group: "Review", empty: "Nothing is waiting on your review." },
  { id: "changed-since", label: "Changes since my review", group: "Review", empty: "Nothing you reviewed has moved." },
  { id: "mine-attention", label: "Needs attention", group: "Mine", empty: "None of your pull requests needs you." },
  { id: "mine-waiting", label: "Waiting on others", group: "Mine", empty: "Nothing of yours is waiting on a reviewer." },
  { id: "mine-ready", label: "Ready", group: "Mine", empty: "Nothing of yours is approved and green." },
  { id: "mine-drafts", label: "Drafts", group: "Mine", empty: "You have no open drafts." },
  { id: "done", label: "Recently done", group: "Other", empty: "Nothing merged, closed or approved in the last 14 days." },
];

export const DEFAULT_VIEW: ViewId = "needs-review";

export function isViewId(v: unknown): v is ViewId {
  return VIEWS.some((view) => view.id === v);
}
