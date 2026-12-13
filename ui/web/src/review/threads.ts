import type { DraftComment, ReviewComment, Side } from "../api/review";
import type { SelectedLineRange } from "../components/diff";

// The diff library names a side by what it shows; GitHub by where it is.
export type DiffSide = "additions" | "deletions";

export const diffSide = (side: Side): DiffSide => (side === "LEFT" ? "deletions" : "additions");
const apiSide = (side: DiffSide | undefined): Side => (side === "deletions" ? "LEFT" : "RIGHT");

// A Thread is a comment on a line and the replies to it, oldest first.
export interface Thread {
  root: ReviewComment;
  comments: ReviewComment[];
}

// threadsOf groups review comments into conversations. A reply whose
// parent is not there starts its own.
export function threadsOf(comments: readonly ReviewComment[]): Thread[] {
  const byId = new Map(comments.map((c) => [c.id, c]));
  const rootOf = (c: ReviewComment): ReviewComment => {
    let at = c;
    for (let hops = 0; hops < comments.length; hops++) {
      const parent = at.in_reply_to_id === undefined ? undefined : byId.get(at.in_reply_to_id);
      if (!parent) break;
      at = parent;
    }
    return at;
  };
  const threads = new Map<number, Thread>();
  for (const c of comments) {
    const root = rootOf(c);
    const thread = threads.get(root.id) ?? { root, comments: [] };
    thread.comments.push(c);
    threads.set(root.id, thread);
  }
  return [...threads.values()];
}

export type Place = Pick<DraftComment, "side" | "line" | "start_line" | "start_side">;

// placeOf is where a new comment goes for a selection: its last line,
// and its first when it covers several.
export function placeOf(range: SelectedLineRange): Place {
  const first = { line: range.start, side: apiSide(range.side) };
  const last = { line: range.end, side: apiSide(range.endSide ?? range.side) };
  if (first.line === last.line && first.side === last.side) return last;
  // A selection dragged upwards ends above where it began.
  const [from, to] = first.side === last.side && first.line > last.line ? [last, first] : [first, last];
  return { side: to.side, line: to.line, start_line: from.line, start_side: from.side };
}
