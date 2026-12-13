import { createRootRoute, createRoute, createRouter, Outlet } from "@tanstack/react-router";

import { NotFound, RouteError } from "./shell/errors";
import { Shell } from "./shell/Shell";
import { InboxView, parseInboxSearch } from "./views/inbox";
import { parseReviewSearch, ReviewView } from "./views/review";
import { parseSignedOutSearch, SignedOutView } from "./views/signed-out";

const rootRoute = createRootRoute({ component: Outlet });

const shellRoute = createRoute({
  getParentRoute: () => rootRoute,
  id: "shell",
  component: Shell,
  errorComponent: RouteError,
  notFoundComponent: NotFound,
});

const inboxRoute = createRoute({ getParentRoute: () => shellRoute, path: "/", validateSearch: parseInboxSearch, component: InboxView });
const reviewRoute = createRoute({ getParentRoute: () => shellRoute, path: "/review", validateSearch: parseReviewSearch, component: ReviewView });

// Outside the shell: the shell asks who is signed in, and this page is
// for when nobody is.
const signedOutRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: "/signed-out",
  validateSearch: parseSignedOutSearch,
  component: function SignedOut() {
    return <SignedOutView {...signedOutRoute.useSearch()} />;
  },
});

// Any other path is not found, inside the frame.
const notFoundRoute = createRoute({ getParentRoute: () => shellRoute, path: "$", component: NotFound });

export const routeTree = rootRoute.addChildren([signedOutRoute, shellRoute.addChildren([inboxRoute, reviewRoute, notFoundRoute])]);

export const router = createRouter({ routeTree, defaultErrorComponent: RouteError, defaultNotFoundComponent: NotFound });

declare module "@tanstack/react-router" {
  interface Register {
    router: typeof router;
  }
}
