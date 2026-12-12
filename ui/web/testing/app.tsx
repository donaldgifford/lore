import { TimeZoneProvider } from "@donaldgifford/design-system/blocks/time";
import { createMemoryHistory, createRouter, RouterProvider } from "@tanstack/react-router";

import { MockStore } from "../src/mock/store";
import { routeTree } from "../src/router";

// appRouter is the app's own route tree over an in-memory history.
export function appRouter(initial = "/") {
  return createRouter({ routeTree, history: createMemoryHistory({ initialEntries: [initial] }) });
}

export function AppHarness({ router }: { router: ReturnType<typeof appRouter> }) {
  return (
    <TimeZoneProvider storageKey="lore.test.zone">
      <MockStore>
        <RouterProvider router={router} />
      </MockStore>
    </TimeZoneProvider>
  );
}
