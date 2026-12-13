import { useQueryClient } from "@tanstack/react-query";
import { useCallback, useEffect, useRef, useState } from "react";

import { type Draft, type DraftInput, type PullRef, reviewKeys, saveDraft } from "../api/review";

// typingDelayMs is how long the screen waits after a keystroke before it
// saves, so a sentence is one request and not forty.
export const typingDelayMs = 400;

export type SaveState = "saved" | "saving" | "failed";

interface Saver {
  // waiting is the newest draft not yet sent.
  waiting: DraftInput | undefined;
  sending: boolean;
  // inFlight is the save on its way, while sending.
  inFlight: Promise<unknown> | undefined;
  timer: ReturnType<typeof setTimeout> | undefined;
}

// useDraftEditor is the review being written: the summary and the line
// comments, saved to the API as they change. Saves go one at a time and
// the newest wins, so a slow answer cannot bring back older text.
export function useDraftEditor(ref: PullRef, headSha: string, initial: Draft) {
  const client = useQueryClient();
  const [draft, setDraft] = useState<DraftInput>({ body: initial.body, comments: initial.comments });
  const [state, setState] = useState<SaveState>("saved");
  const saver = useRef<Saver>({ waiting: undefined, sending: false, inFlight: undefined, timer: undefined });

  const send = useCallback(async () => {
    const s = saver.current;
    if (s.sending || !s.waiting) return;
    const sent = s.waiting;
    s.waiting = undefined;
    s.sending = true;
    setState("saving");
    let failed = false;
    try {
      s.inFlight = saveDraft(ref, headSha, sent);
      await s.inFlight;
      if (!s.waiting) setState("saved");
    } catch {
      // Kept for the next change, or the retry button.
      s.waiting ??= sent;
      failed = true;
      setState("failed");
    } finally {
      s.sending = false;
    }
    if (s.waiting && !failed) void send();
  }, [ref, headSha]);

  // change replaces the draft and saves it after delayMs.
  const change = useCallback(
    (next: DraftInput, delayMs = 0) => {
      setDraft(next);
      // The cache is what the screen opens with when it comes back to
      // this pull request.
      client.setQueryData<Draft>(reviewKeys.draft(ref, headSha), (old) => (old ? { ...old, ...next } : old));
      const s = saver.current;
      s.waiting = next;
      clearTimeout(s.timer);
      s.timer = setTimeout(() => void send(), delayMs);
    },
    [client, ref, headSha, send],
  );

  // Leaving the pull request sends what was still waiting.
  useEffect(() => {
    const s = saver.current;
    return () => {
      clearTimeout(s.timer);
      if (s.waiting && !s.sending) {
        void saveDraft(ref, headSha, s.waiting).catch(() => undefined);
        s.waiting = undefined;
      }
    };
  }, [ref, headSha]);

  // hold saves what is waiting now and returns when no save is on its
  // way, so that a review about to be sent is not followed by an older
  // draft of itself, and is still a draft if GitHub will not take it.
  const hold = useCallback(async () => {
    const s = saver.current;
    clearTimeout(s.timer);
    await s.inFlight?.catch(() => undefined);
    await send();
  }, [send]);

  // sent empties the draft once GitHub has it as a review: the API has
  // removed its copy, so nothing is saved.
  const sent = useCallback(() => {
    const empty: DraftInput = { body: "", comments: [] };
    setDraft(empty);
    setState("saved");
    client.setQueryData<Draft>(reviewKeys.draft(ref, headSha), (old) => (old ? { ...old, ...empty } : old));
  }, [client, ref, headSha]);

  return { draft, change, state, retry: () => void send(), hold, sent };
}
