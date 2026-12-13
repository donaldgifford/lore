import { type DiffLineAnnotation, type FileDiffMetadata, parsePatchFiles, registerCustomCSSVariableTheme, type SelectedLineRange } from "@pierre/diffs";
import { FileDiff, Virtualizer, WorkerPoolContextProvider } from "@pierre/diffs/react";
import { type CSSProperties, type ReactNode, useSyncExternalStore } from "react";

export type { DiffLineAnnotation, FileDiffMetadata, SelectedLineRange };

// The diff takes its colours from the design system: a Shiki theme made
// of CSS variables, each defaulting to one of the package's tokens. The
// variables resolve inside the library's shadow root because custom
// properties inherit through it, so light and dark follow the page.
const THEME = "lore-tokens";

registerCustomCSSVariableTheme(THEME, {
  foreground: "var(--foreground)",
  background: "var(--card)",
  "token-comment": "var(--muted-foreground)",
  "token-string": "var(--chart-2)",
  "token-string-expression": "var(--chart-2)",
  "token-constant": "var(--chart-4)",
  "token-keyword": "var(--chart-5)",
  "token-parameter": "var(--foreground)",
  "token-function": "var(--chart-1)",
  "token-punctuation": "var(--muted-foreground)",
  "token-link": "var(--primary)",
  "token-inserted": "var(--success)",
  "token-deleted": "var(--destructive)",
});

// The library's own knobs, pointed at the same tokens.
const hostStyle = {
  "--diffs-font-family": "var(--font-mono)",
  "--diffs-font-size": "12px",
  "--diffs-line-height": "20px",
  "--diffs-addition-color-override": "var(--success)",
  "--diffs-deletion-color-override": "var(--destructive)",
  "--diffs-modified-color-override": "var(--info)",
} as CSSProperties;

// The page is dark or light by a class on <html> (the design system's
// rule), not by what the operating system prefers, and the diff has to
// agree with the page: its own light-dark() colours follow what it is
// told here.
function watchPageTheme(onChange: () => void): () => void {
  const observer = new MutationObserver(onChange);
  observer.observe(document.documentElement, { attributes: true, attributeFilter: ["class"] });
  return () => observer.disconnect();
}

const pageTheme = () => (document.documentElement.classList.contains("dark") ? "dark" : "light");

export function usePageTheme(): "dark" | "light" {
  return useSyncExternalStore(watchPageTheme, pageTheme, () => "dark");
}

// filesOf parses a patch as GitHub returns it into one entry per file.
export function filesOf(patch: string): FileDiffMetadata[] {
  return parsePatchFiles(patch).flatMap((p) => p.files);
}

export type DiffStyle = "unified" | "split";

// How changed lines are compared within themselves. The workers have to
// be told the same thing the components are.
const lineDiffType = "word";

// DiffWorkers gives the diffs under it a pool of workers to highlight
// in, so a large file does not hold up the page. Without a factory (a
// test, or a browser with no workers) they highlight where they are.
export function DiffWorkers({ factory, children }: { factory: (() => Worker) | undefined; children: ReactNode }) {
  if (!factory) return <>{children}</>;
  return (
    <WorkerPoolContextProvider poolOptions={{ workerFactory: factory }} highlighterOptions={{ theme: THEME, lineDiffType }}>
      {children}
    </WorkerPoolContextProvider>
  );
}

// DiffScroller is the scrolling column the file diffs sit in. The
// library renders only the lines near what is on screen, measured
// against this element, so it has to be the one that scrolls.
export function DiffScroller({ className, children }: { className?: string; children: ReactNode }) {
  return (
    <Virtualizer className="max-h-[calc(100dvh-4.5rem)] overflow-y-auto lg:sticky lg:top-14" {...(className ? { contentClassName: className } : {})}>
      {children}
    </Virtualizer>
  );
}

interface PatchFileProps<A> {
  file: FileDiffMetadata;
  diffStyle: DiffStyle;
  annotations: DiffLineAnnotation<A>[];
  renderAnnotation: (annotation: DiffLineAnnotation<A>) => ReactNode;
  selected: SelectedLineRange | null;
  onSelect: (range: SelectedLineRange | null) => void;
}

// PatchFile is one file's diff. The file header is the page's, so the
// library's is off.
export function PatchFile<A>({ file, diffStyle, annotations, renderAnnotation, selected, onSelect }: PatchFileProps<A>) {
  const themeType = usePageTheme();
  return (
    <FileDiff<A>
      fileDiff={file}
      style={hostStyle}
      lineAnnotations={annotations}
      renderAnnotation={renderAnnotation}
      selectedLines={selected}
      options={{
        theme: THEME,
        themeType,
        diffStyle,
        disableFileHeader: true,
        overflow: "scroll",
        lineDiffType,
        enableLineSelection: true,
        onLineSelected: onSelect,
      }}
    />
  );
}
