import { createContext } from "react";

// WorkerFactoryContext is how the review screen gets the workers its
// diffs highlight in. The entry point provides it, because building a
// worker is the bundler's business; where there is none (the tests) the
// diffs highlight on the page.
export const WorkerFactoryContext = createContext<(() => Worker) | undefined>(undefined);
