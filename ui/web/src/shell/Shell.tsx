import { EmptyState } from "@donaldgifford/design-system/blocks/empty-state";
import { TimeZoneToggle } from "@donaldgifford/design-system/blocks/time";
import { Breadcrumb, BreadcrumbItem, BreadcrumbList, BreadcrumbPage } from "@donaldgifford/design-system/components/breadcrumb";
import { Badge } from "@donaldgifford/design-system/components/badge";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuGroup,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "@donaldgifford/design-system/components/dropdown-menu";
import { Separator } from "@donaldgifford/design-system/components/separator";
import { Toaster } from "@donaldgifford/design-system/components/sonner";
import { SidebarInset, SidebarMenuBadge, SidebarMenuButton, SidebarMenuItem, SidebarProvider, SidebarTrigger, useSidebar } from "@donaldgifford/design-system/components/sidebar";
import { AppSwitcher } from "@donaldgifford/design-system/shell/app-switcher";
import { AvatarMark, ShellSidebar, ShellSidebarGroup, ShellSidebarIdentity } from "@donaldgifford/design-system/shell/sidebar";
import { initialsOf, TopBarLayout } from "@donaldgifford/design-system/shell/top-bar";
import { IconEyeOff, IconLogout } from "@tabler/icons-react";
import { Link, Outlet, useLocation, useSearch } from "@tanstack/react-router";
import { useState } from "react";

import { APPS } from "./config";
import { VIEWS } from "../mock/data";
import { useStore } from "../mock/store";
import { SessionGate, useMe, useSignOut } from "../session";
import { labelFor, VIEW_GROUPS, VIEW_ICONS } from "./nav";

// Shell is everything a signed-in person sees: nothing inside it renders
// until the session says who they are.
export function Shell() {
  return (
    <SessionGate>
      <Frame />
    </SessionGate>
  );
}

// Frame is composed from the design system's parts: a full-height
// sidebar that collapses to an icon rail, and a top bar over the content.
function Frame() {
  const [open, setOpen] = useState(true);
  const me = useMe();
  return (
    <SidebarProvider open={open} onOpenChange={setOpen}>
      <AppSidebar />
      <SidebarInset className="min-w-0">
        <AppTopBar />
        <main className="px-[18px] py-4">
          <div className="mx-auto max-w-[1400px] space-y-5">
            {me.visible_repositories === 0 ? <NoRepositories /> : <Outlet />}
          </div>
        </main>
      </SidebarInset>
      <Toaster position="bottom-right" />
    </SidebarProvider>
  );
}

// AppSidebar is the inbox's views. The view in the URL is the active
// entry, on the inbox and on the review screen walking that view.
function AppSidebar() {
  const store = useStore();
  const { pathname } = useLocation();
  const search: { view?: unknown } = useSearch({ strict: false });
  const active = pathname === "/" || pathname === "/review" ? (VIEWS.find((v) => v.id === search.view)?.id ?? "needs-review") : undefined;
  const { isMobile, setOpenMobile } = useSidebar();
  const chosen = () => {
    if (isMobile) setOpenMobile(false);
  };
  return (
    <ShellSidebar
      label="Primary"
      header={<AppSwitcher apps={APPS} current="lore" home={<Link to="/" search={{ view: "needs-review" }} onClick={chosen} />} />}
      footer={<AccountMenu />}
    >
      {VIEW_GROUPS.map((group) => (
        <ShellSidebarGroup key={group} label={group}>
          {VIEWS.filter((v) => v.group === group).map((v) => {
            const Icon = VIEW_ICONS[v.id];
            const count = store.inView(v.id).length;
            return (
              <SidebarMenuItem key={v.id}>
                <SidebarMenuButton isActive={v.id === active} tooltip={v.label} render={<Link to="/" search={{ view: v.id }} onClick={chosen} />}>
                  <Icon aria-hidden="true" />
                  <span>{v.label}</span>
                </SidebarMenuButton>
                <SidebarMenuBadge className={count === 0 ? "opacity-40" : undefined}>{count}</SidebarMenuBadge>
              </SidebarMenuItem>
            );
          })}
        </ShellSidebarGroup>
      ))}
    </ShellSidebar>
  );
}

// AccountMenu is the sidebar's foot: who is signed in, and the way out.
// The mark is initials, not the GitHub avatar: the page loads nothing
// from another origin.
function AccountMenu() {
  const me = useMe();
  const signOut = useSignOut();
  const { isMobile } = useSidebar();
  const name = me.name || me.login;
  return (
    <DropdownMenu>
      <DropdownMenuTrigger render={<SidebarMenuButton size="lg" />}>
        <span className="sr-only">Account: </span>
        <ShellSidebarIdentity mark={<AvatarMark initials={initialsOf(name, me.login)} />} title={name} subtitle={me.admin ? `@${me.login} · admin` : `@${me.login}`} />
      </DropdownMenuTrigger>
      <DropdownMenuContent data-slot="account-menu" side={isMobile ? "bottom" : "right"} align="end" sideOffset={6} className="min-w-56">
        <DropdownMenuGroup>
          <DropdownMenuLabel>Signed in as {me.login}</DropdownMenuLabel>
        </DropdownMenuGroup>
        <DropdownMenuSeparator />
        <DropdownMenuItem onClick={signOut}>
          <IconLogout aria-hidden="true" />
          Sign out
        </DropdownMenuItem>
      </DropdownMenuContent>
    </DropdownMenu>
  );
}

// NoRepositories is what someone sees who signed in and may see nothing:
// lore shows only repositories GitHub says they can read.
function NoRepositories() {
  const me = useMe();
  return (
    <EmptyState
      icon={IconEyeOff}
      title="No repositories visible"
      description={`lore shows the repositories @${me.login} can read on GitHub among the ones it follows, and right now that is none. If you were just given access, it can take a few minutes to show.`}
    />
  );
}

function AppTopBar() {
  const { pathname } = useLocation();
  return (
    <TopBarLayout
      start={
        <>
          <SidebarTrigger />
          <Separator orientation="vertical" className="mx-1 h-4" />
          <Breadcrumb>
            <BreadcrumbList>
              <BreadcrumbItem>
                <BreadcrumbPage>{labelFor(pathname)}</BreadcrumbPage>
              </BreadcrumbItem>
            </BreadcrumbList>
          </Breadcrumb>
        </>
      }
      end={
        <>
          {/* The mockup's data is invented; say so on every page. */}
          <Badge variant="warning">fixture data</Badge>
          <TimeZoneToggle />
        </>
      }
    />
  );
}
