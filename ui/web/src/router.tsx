import { createRootRoute, createRoute, createRouter, Outlet } from "@tanstack/react-router";

import { NotFound, RouteError } from "./shell/errors";
import { Shell } from "./shell/Shell";
import { InboxView } from "./views/inbox";

const rootRoute = createRootRoute({ component: Outlet });

const shellRoute = createRoute({
  getParentRoute: () => rootRoute,
  id: "shell",
  component: Shell,
  errorComponent: RouteError,
  notFoundComponent: NotFound,
});

const inboxRoute = createRoute({ getParentRoute: () => shellRoute, path: "/", component: InboxView });

// Any other path is not found, inside the frame.
const notFoundRoute = createRoute({ getParentRoute: () => shellRoute, path: "$", component: NotFound });

export const routeTree = rootRoute.addChildren([shellRoute.addChildren([inboxRoute, notFoundRoute])]);

export const router = createRouter({ routeTree, defaultErrorComponent: RouteError, defaultNotFoundComponent: NotFound });

declare module "@tanstack/react-router" {
  interface Register {
    router: typeof router;
  }
}
