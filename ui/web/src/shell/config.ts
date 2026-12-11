import type { SwitcherApp } from "@donaldgifford/design-system/shell/app-switcher";
import { IconBooks } from "@tabler/icons-react";

// LORE is this app in the sidebar header: the package's AppSwitcher with
// one app renders the identity as a link home.
export const LORE: SwitcherApp = { id: "lore", name: "lore", subtitle: "review · history", icon: IconBooks, url: "/" };

export const APPS: readonly SwitcherApp[] = [LORE];
