import { IconInbox, type TablerIcon } from "@tabler/icons-react";

// The sidebar is one array, so a page adds its entry by editing data,
// not markup.
export type NavGroup = "WORK";

export type AppPath = "/";

export interface NavItem {
  group: NavGroup;
  label: string;
  to: AppPath;
  icon: TablerIcon;
}

export const NAV: readonly NavItem[] = [{ group: "WORK", label: "Inbox", to: "/", icon: IconInbox }];

export const GROUP_LABELS: Record<NavGroup, string> = { WORK: "Work" };

const groupOrder: readonly NavGroup[] = ["WORK"];

export function navGroups(items: readonly NavItem[]): [NavGroup, NavItem[]][] {
  return groupOrder.map((g): [NavGroup, NavItem[]] => [g, items.filter((i) => i.group === g)]).filter(([, is]) => is.length > 0);
}

// labelFor is the nav entry a path belongs to: its own, or its section's
// for a detail page.
export function labelFor(pathname: string): string {
  const exact = NAV.find((n) => n.to === pathname);
  const section = exact ?? NAV.filter((n) => n.to !== "/" && pathname.startsWith(`${n.to}/`)).sort((a, b) => b.to.length - a.to.length)[0];
  return section?.label ?? "lore";
}
