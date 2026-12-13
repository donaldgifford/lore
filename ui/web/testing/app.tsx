import { TimeZoneProvider } from "@donaldgifford/design-system/blocks/time";
import { createMemoryHistory, createRouter, RouterProvider } from "@tanstack/react-router";

import { MockStore } from "../src/mock/store";
import { routeTree } from "../src/router";
import { type Me, SessionProvider, type SessionSource } from "../src/session";

// appRouter is the app's own route tree over an in-memory history.
export function appRouter(initial = "/") {
  return createRouter({ routeTree, history: createMemoryHistory({ initialEntries: [initial] }) });
}

// testMe is who the harness is signed in as.
export const testMe: Me = { id: 1, login: "alice", name: "Alice Example", avatar_url: "", admin: false, visible_repositories: 3 };

// signedIn is a session that is already there, so a test's first render
// is the app. Override any part of it.
export function signedIn(over: Partial<SessionSource> = {}): SessionSource {
  return { initial: testMe, load: () => Promise.resolve(testMe), signIn: () => {}, signOut: () => {}, ...over };
}

export function AppHarness({ router, session = signedIn() }: { router: ReturnType<typeof appRouter>; session?: SessionSource }) {
  return (
    <TimeZoneProvider storageKey="lore.test.zone">
      <SessionProvider source={session}>
        <MockStore>
          <RouterProvider router={router} />
        </MockStore>
      </SessionProvider>
    </TimeZoneProvider>
  );
}
