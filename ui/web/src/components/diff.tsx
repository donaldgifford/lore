import { type DiffLineAnnotation, type FileDiffMetadata, parsePatchFiles, registerCustomCSSVariableTheme, type SelectedLineRange } from "@pierre/diffs";
import { FileDiff } from "@pierre/diffs/react";
import type { CSSProperties, ReactNode } from "react";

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

// filesOf parses a patch as GitHub returns it into one entry per file.
export function filesOf(patch: string): FileDiffMetadata[] {
  return parsePatchFiles(patch).flatMap((p) => p.files);
}

export type DiffStyle = "unified" | "split";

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
  return (
    <FileDiff<A>
      fileDiff={file}
      style={hostStyle}
      lineAnnotations={annotations}
      renderAnnotation={renderAnnotation}
      selectedLines={selected}
      options={{
        theme: THEME,
        themeType: "system",
        diffStyle,
        disableFileHeader: true,
        overflow: "scroll",
        lineDiffType: "word",
        enableLineSelection: true,
        onLineSelected: onSelect,
      }}
    />
  );
}
