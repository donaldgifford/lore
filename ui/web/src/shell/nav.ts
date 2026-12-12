import { IconAlertTriangle, IconAt, IconCircleCheck, IconClock, IconEye, IconGitPullRequestDraft, IconHistory, IconRefresh, type TablerIcon } from "@tabler/icons-react";

import type { View, ViewId } from "../mock/data";

// The sidebar is the inbox: its entries are the inbox views, in their
// groups, each with a count. The icons are what is left of an entry when
// the sidebar collapses to a rail.
export const VIEW_GROUPS: readonly View["group"][] = ["Review", "Mine", "Other"];

export const VIEW_ICONS: Record<ViewId, TablerIcon> = {
  "needs-review": IconEye,
  "changed-since": IconRefresh,
  "mine-attention": IconAlertTriangle,
  "mine-waiting": IconClock,
  "mine-ready": IconCircleCheck,
  "mine-drafts": IconGitPullRequestDraft,
  assigned: IconAt,
  done: IconHistory,
};

const PAGE_LABELS: Record<string, string> = { "/": "Inbox", "/review": "Review" };

// labelFor names the page a path belongs to, for the top bar.
export function labelFor(pathname: string): string {
  return PAGE_LABELS[pathname] ?? "lore";
}
