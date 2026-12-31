import { useQueryClient } from "@tanstack/react-query";
import { useCallback, useEffect, useRef, useState } from "react";

import { inboxKeys } from "../api/inbox";
import { type DraftInput, headMoved, type HeadMoved, type PullRef, rememberSent, type ReviewEvent, reviewKeys, type Sent, submitReview } from "../api/review";

// Submission is where the review being written stands with GitHub.
export type Submission =
  | { status: "writing" }
  | { status: "sending"; event: ReviewEvent }
  | { status: "sent"; event: ReviewEvent; sent: Sent }
  | { status: "failed"; event: ReviewEvent; error: Error }
  // moved: the approval was refused because the pull request has
  // commits the person was not shown.
  | { status: "moved"; moved: HeadMoved };

// confirmWithinMs is how long a first press of approve or request
// changes waits for the second.
export const confirmWithinMs = 4000;

// catchUpMs is when the inbox and the pull request are read again after
// a review is sent. The
// worker reads the pull request the moment GitHub takes the review, and
// the inbox changes when it has: there is nothing to wait on but time.
const catchUpMs = [1500, 5000];

interface Editor {
  draft: DraftInput;
  hold: () => Promise<void>;
  sent: () => void;
}

// useSubmit sends the draft to GitHub as a review. What is sent is what
// is on the screen, on the head commit the screen shows.
export function useSubmit(ref: PullRef, headSha: string, editor: Editor) {
  const client = useQueryClient();
  const [submission, setSubmission] = useState<Submission>({ status: "writing" });
  const timers = useRef<ReturnType<typeof setTimeout>[]>([]);
  useEffect(() => () => timers.current.forEach(clearTimeout), []);

  const { draft, hold, sent: clear } = editor;
  const submit = useCallback(
    async (event: ReviewEvent) => {
      setSubmission({ status: "sending", event });
      await hold();
      try {
        const sent = await submitReview(ref, headSha, event, draft);
        clear();
        // Kept past this screen: coming back to the pull request shows it.
        rememberSent(client, ref, headSha, event, sent);
        setSubmission({ status: "sent", event, sent });
        const refresh = () => {
          void client.invalidateQueries({ queryKey: inboxKeys.all });
          void client.invalidateQueries({ queryKey: reviewKeys.pull(ref) });
          void client.invalidateQueries({ queryKey: reviewKeys.comments(ref) });
        };
        refresh();
        timers.current.push(...catchUpMs.map((ms) => setTimeout(refresh, ms)));
      } catch (error) {
        const moved = headMoved(error);
        setSubmission(moved ? { status: "moved", moved } : { status: "failed", event, error: error instanceof Error ? error : new Error(String(error)) });
      }
    },
    [client, ref, headSha, draft, hold, clear],
  );

  return { submission, submit, again: () => setSubmission({ status: "writing" }) };
}

// useConfirm makes an action take two presses: the first arms it and
// the second, within confirmWithinMs, does it. No dialog is opened.
export function useConfirm<T>(act: (what: T) => void) {
  const [armed, setArmed] = useState<T | null>(null);
  const timer = useRef<ReturnType<typeof setTimeout>>(undefined);
  useEffect(() => () => clearTimeout(timer.current), []);

  const disarm = useCallback(() => {
    clearTimeout(timer.current);
    setArmed(null);
  }, []);
  const press = (what: T) => {
    clearTimeout(timer.current);
    if (armed === what) {
      setArmed(null);
      act(what);
      return;
    }
    setArmed(what);
    timer.current = setTimeout(() => setArmed(null), confirmWithinMs);
  };
  return { armed, press, disarm };
}
