import { describe, expect, test } from "bun:test";

import type { ReviewComment } from "../api/review";
import { diffSide, placeOf, threadsOf } from "./threads";

const comment = (id: number, over: Partial<ReviewComment> = {}): ReviewComment => ({
  id,
  author: { login: "bob", bot: false },
  body: `comment ${id}`,
  path: "a.go",
  side: "RIGHT",
  line: 7,
  commit_sha: "d31467b",
  diff_hunk: "@@",
  outdated: false,
  created_at: "2026-12-01T09:00:00Z",
  updated_at: "2026-12-01T09:00:00Z",
  ...over,
});

describe("threadsOf", () => {
  test("puts each reply under the comment that started the conversation", () => {
    const threads = threadsOf([comment(1), comment(2, { in_reply_to_id: 1 }), comment(3, { line: 24 }), comment(4, { in_reply_to_id: 2 })]);
    expect(threads.map((t) => [t.root.id, t.comments.map((c) => c.id)])).toEqual([
      [1, [1, 2, 4]],
      [3, [3]],
    ]);
  });

  test("a reply whose parent is gone starts its own, and a loop ends", () => {
    const threads = threadsOf([comment(5, { in_reply_to_id: 99 }), comment(6, { in_reply_to_id: 7 }), comment(7, { in_reply_to_id: 6 })]);
    expect(threads[0]).toMatchObject({ root: { id: 5 }, comments: [{ id: 5 }] });
    // Two comments that answer each other still each land in one thread.
    expect(threads.flatMap((t) => t.comments.map((c) => c.id)).sort()).toEqual([5, 6, 7]);
  });
});

describe("placeOf", () => {
  test("one line is that line", () => {
    expect(placeOf({ start: 4, end: 4, side: "additions" })).toEqual({ side: "RIGHT", line: 4 });
    expect(placeOf({ start: 4, end: 4, side: "deletions" })).toEqual({ side: "LEFT", line: 4 });
  });

  test("several lines run from the first to the last, whichever way they were dragged", () => {
    const want = { side: "RIGHT", line: 9, start_line: 4, start_side: "RIGHT" } as const;
    expect(placeOf({ start: 4, end: 9, side: "additions" })).toEqual(want);
    expect(placeOf({ start: 9, end: 4, side: "additions" })).toEqual(want);
  });

  test("a selection across sides keeps each end's side", () => {
    expect(placeOf({ start: 3, side: "deletions", end: 5, endSide: "additions" })).toEqual({ side: "RIGHT", line: 5, start_line: 3, start_side: "LEFT" });
  });
});

test("diffSide names a side as the diff library does", () => {
  expect(diffSide("LEFT")).toBe("deletions");
  expect(diffSide("RIGHT")).toBe("additions");
});
