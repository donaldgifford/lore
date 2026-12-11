import { TimeZoneToggle } from "@donaldgifford/design-system/blocks/time";
import { Breadcrumb, BreadcrumbItem, BreadcrumbList, BreadcrumbPage } from "@donaldgifford/design-system/components/breadcrumb";
import { Separator } from "@donaldgifford/design-system/components/separator";
import { SidebarInset, SidebarMenuButton, SidebarMenuItem, SidebarProvider, SidebarTrigger, useSidebar } from "@donaldgifford/design-system/components/sidebar";
import { AppSwitcher } from "@donaldgifford/design-system/shell/app-switcher";
import { ShellSidebar, ShellSidebarGroup } from "@donaldgifford/design-system/shell/sidebar";
import { TopBarLayout } from "@donaldgifford/design-system/shell/top-bar";
import { Link, Outlet, useLocation, useMatchRoute } from "@tanstack/react-router";
import { useState } from "react";

import { APPS } from "./config";
import { GROUP_LABELS, labelFor, NAV, navGroups } from "./nav";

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
    </SidebarProvider>
  );
}

function AppSidebar() {
  const matchRoute = useMatchRoute();
  const { isMobile, setOpenMobile } = useSidebar();
  const chosen = () => {
    if (isMobile) setOpenMobile(false);
  };
  return (
    <ShellSidebar label="Primary" header={<AppSwitcher apps={APPS} current="lore" home={<Link to="/" onClick={chosen} />} />}>
      {navGroups(NAV).map(([group, items]) => (
        <ShellSidebarGroup key={group} label={GROUP_LABELS[group]}>
          {items.map((n) => (
            <SidebarMenuItem key={n.to}>
              <SidebarMenuButton
                isActive={Boolean(matchRoute({ to: n.to, fuzzy: n.to !== "/" }))}
                tooltip={n.label}
                render={<Link to={n.to} activeOptions={{ exact: n.to === "/" }} onClick={chosen} />}
              >
                <n.icon aria-hidden="true" />
                <span>{n.label}</span>
              </SidebarMenuButton>
            </SidebarMenuItem>
          ))}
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
      end={<TimeZoneToggle />}
    />
  );
}
