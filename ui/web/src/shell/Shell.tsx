import { TimeZoneToggle } from "@donaldgifford/design-system/blocks/time";
import { Breadcrumb, BreadcrumbItem, BreadcrumbList, BreadcrumbPage } from "@donaldgifford/design-system/components/breadcrumb";
import { Badge } from "@donaldgifford/design-system/components/badge";
import { Separator } from "@donaldgifford/design-system/components/separator";
import { Toaster } from "@donaldgifford/design-system/components/sonner";
import { SidebarInset, SidebarMenuBadge, SidebarMenuButton, SidebarMenuItem, SidebarProvider, SidebarTrigger, useSidebar } from "@donaldgifford/design-system/components/sidebar";
import { AppSwitcher } from "@donaldgifford/design-system/shell/app-switcher";
import { ShellSidebar, ShellSidebarGroup } from "@donaldgifford/design-system/shell/sidebar";
import { TopBarLayout } from "@donaldgifford/design-system/shell/top-bar";
import { Link, Outlet, useLocation, useSearch } from "@tanstack/react-router";
import { useState } from "react";

import { APPS } from "./config";
import { VIEWS } from "../mock/data";
import { useStore } from "../mock/store";
import { labelFor, VIEW_GROUPS, VIEW_ICONS } from "./nav";

// Shell is the frame, composed from the design system's parts: a
// full-height sidebar that collapses to an icon rail, and a top bar over
// the content.
export function Shell() {
  const [open, setOpen] = useState(true);
  return (
    <SidebarProvider open={open} onOpenChange={setOpen}>
      <AppSidebar />
      <SidebarInset className="min-w-0">
        <AppTopBar />
        <main className="px-[18px] py-4">
          <div className="mx-auto max-w-[1400px] space-y-5">
            <Outlet />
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
    <ShellSidebar label="Primary" header={<AppSwitcher apps={APPS} current="lore" home={<Link to="/" search={{ view: "needs-review" }} onClick={chosen} />} />}>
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
