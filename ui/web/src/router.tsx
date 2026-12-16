import { createRootRoute, createRoute, createRouter, lazyRouteComponent, Outlet } from "@tanstack/react-router";

import { NotFound, RouteError } from "./shell/errors";
import { Shell } from "./shell/Shell";
import { InboxView, parseInboxSearch } from "./views/inbox";
import { parseReviewSearch } from "./views/review-search";
import { validatePageSearch, SearchView } from "./views/search";
import { parseSignedOutSearch, SignedOutView } from "./views/signed-out";
import { StatusView } from "./views/status";

const rootRoute = createRootRoute({ component: Outlet });

const shellRoute = createRoute({
  getParentRoute: () => rootRoute,
  id: "shell",
  component: Shell,
  errorComponent: RouteError,
  notFoundComponent: NotFound,
});

const inboxRoute = createRoute({ getParentRoute: () => shellRoute, path: "/", validateSearch: parseInboxSearch, component: InboxView });
// The review screen brings the diff library with it, so it is loaded when
// someone opens it and stays out of the bundle the inbox needs.
const reviewRoute = createRoute({
  getParentRoute: () => shellRoute,
  path: "/review",
  validateSearch: parseReviewSearch,
  component: lazyRouteComponent(() => import("./views/review"), "ReviewView"),
});

// Search across issues, pull requests and comments, opened from the top
// bar or with ⌘K or /.
const searchRoute = createRoute({ getParentRoute: () => shellRoute, path: "/search", validateSearch: validatePageSearch, component: SearchView });

// One issue or pull request and its conversation, which search results
// and the review screen link to.
const threadRoute = createRoute({
  getParentRoute: () => shellRoute,
  path: "/t/$owner/$repo/$number",
  component: lazyRouteComponent(() => import("./views/thread"), "ThreadView"),
});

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

// Outside the shell too: anyone may read the status, signed in or not,
// and it must answer when sign-in is what broke.
const statusRoute = createRoute({ getParentRoute: () => rootRoute, path: "/status", component: StatusView });

// Any other path is not found, inside the frame.
const notFoundRoute = createRoute({ getParentRoute: () => shellRoute, path: "$", component: NotFound });

export const routeTree = rootRoute.addChildren([signedOutRoute, statusRoute, shellRoute.addChildren([inboxRoute, reviewRoute, searchRoute, threadRoute, notFoundRoute])]);

export const router = createRouter({ routeTree, defaultErrorComponent: RouteError, defaultNotFoundComponent: NotFound });

declare module "@tanstack/react-router" {
  interface Register {
    router: typeof router;
  }
}
