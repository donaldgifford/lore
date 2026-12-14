// index.css is the design system's stylesheet: Tailwind, the tokens, both
// themes and the fonts. The app defines no tokens of its own.
import "./index.css";

import { TimeZoneProvider } from "@donaldgifford/design-system/blocks/time";
import { QueryClientProvider } from "@tanstack/react-query";
import { RouterProvider } from "@tanstack/react-router";
import { StrictMode } from "react";
import { createRoot } from "react-dom/client";
// Vite builds the diff library's worker as its own file and hands back
// a constructor for it. The library itself is not imported here.
import DiffWorker from "@pierre/diffs/worker/worker.js?worker";

import { newQueryClient } from "./api/query";
import { WorkerFactoryContext } from "./review/workers";
import { router } from "./router";

const root = document.getElementById("root");
if (!root) {
  throw new Error("missing #root");
}

const newDiffWorker = () => new DiffWorker();

createRoot(root).render(
  <StrictMode>
    <QueryClientProvider client={newQueryClient()}>
      <TimeZoneProvider storageKey="lore.zone">
        <WorkerFactoryContext value={newDiffWorker}>
          <RouterProvider router={router} />
        </WorkerFactoryContext>
      </TimeZoneProvider>
    </QueryClientProvider>
  </StrictMode>,
);
