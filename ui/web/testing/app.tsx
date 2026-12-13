import { TimeZoneProvider } from "@donaldgifford/design-system/blocks/time";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { createMemoryHistory, createRouter, RouterProvider } from "@tanstack/react-router";

import { setApiFetch } from "../src/api/client";
import { MockStore } from "../src/mock/store";
import { routeTree } from "../src/router";
import { type Me, SessionProvider, type SessionSource } from "../src/session";
import { type FakeApi, fakeApi } from "./api";
import { useState } from "react";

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

interface HarnessProps {
  router: ReturnType<typeof appRouter>;
  session?: SessionSource;
  // api answers the app's calls: the fixtures, unless a test says otherwise.
  api?: FakeApi;
}

// AppHarness is the app as main.tsx mounts it, signed in, with the API
// answered from the fixtures and nothing retried or polled twice.
export function AppHarness({ router, session = signedIn(), api }: HarnessProps) {
  const [client] = useState(() => {
    setApiFetch((api ?? fakeApi()).fetch);
    return new QueryClient({ defaultOptions: { queries: { retry: false, staleTime: Infinity } } });
  });
  return (
    <QueryClientProvider client={client}>
      <TimeZoneProvider storageKey="lore.test.zone">
        <SessionProvider source={session}>
          <MockStore>
            <RouterProvider router={router} />
          </MockStore>
        </SessionProvider>
      </TimeZoneProvider>
    </QueryClientProvider>
  );
}
