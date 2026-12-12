import { createContext, type ReactNode, useCallback, useContext, useMemo, useState } from "react";

import { PULLS, type Pull, type Side, type ViewId } from "./data";

export type Verdict = "approve" | "request_changes" | "comment";

export interface DraftComment {
  id: string;
  path: string;
  side: Side;
  line: number;
  body: string;
}

export interface Submitted {
  verdict: Verdict;
  headSha: string;
  comments: number;
}

interface Store {
  // pulls is the fixture list with this session's reviews applied: a
  // reviewed pull request leaves its view for "Recently done".
  pulls: readonly Pull[];
  inView: (view: ViewId) => readonly Pull[];
  find: (id: string) => Pull | undefined;
  submitted: ReadonlyMap<string, Submitted>;
  submit: (pull: Pull, verdict: Verdict, comments: number) => void;
  viewed: ReadonlySet<string>;
  toggleViewed: (pullId: string, path: string) => void;
  drafts: ReadonlyMap<string, readonly DraftComment[]>;
  addDraft: (pullId: string, draft: Omit<DraftComment, "id">) => void;
  removeDraft: (pullId: string, draftId: string) => void;
}

const Context = createContext<Store | null>(null);

const verdictReason: Record<Verdict, string> = {
  approve: "you approved just now",
  request_changes: "you requested changes just now",
  comment: "you commented just now",
};

// MockStore holds what a session does to the fixtures, in memory. It is
// the stand-in for the API and goes when the API arrives.
export function MockStore({ children }: { children: ReactNode }) {
  const [submitted, setSubmitted] = useState<ReadonlyMap<string, Submitted>>(new Map());
  const [viewed, setViewed] = useState<ReadonlySet<string>>(new Set());
  const [drafts, setDrafts] = useState<ReadonlyMap<string, readonly DraftComment[]>>(new Map());

  const pulls = useMemo(
    () =>
      PULLS.map((p): Pull => {
        const s = submitted.get(p.id);
        return s ? { ...p, view: "done", reason: verdictReason[s.verdict], updatedAt: new Date().toISOString() } : p;
      }),
    [submitted],
  );

  const submit = useCallback((pull: Pull, verdict: Verdict, comments: number) => {
    setSubmitted((m) => new Map(m).set(pull.id, { verdict, headSha: pull.headSha, comments }));
    setDrafts((m) => {
      const next = new Map(m);
      next.delete(pull.id);
      return next;
    });
  }, []);

  const toggleViewed = useCallback((pullId: string, path: string) => {
    setViewed((s) => {
      const key = `${pullId}:${path}`;
      const next = new Set(s);
      if (!next.delete(key)) next.add(key);
      return next;
    });
  }, []);

  const addDraft = useCallback((pullId: string, draft: Omit<DraftComment, "id">) => {
    setDrafts((m) => new Map(m).set(pullId, [...(m.get(pullId) ?? []), { ...draft, id: crypto.randomUUID() }]));
  }, []);

  const removeDraft = useCallback((pullId: string, draftId: string) => {
    setDrafts((m) => new Map(m).set(pullId, (m.get(pullId) ?? []).filter((d) => d.id !== draftId)));
  }, []);

  const store = useMemo<Store>(
    () => ({
      pulls,
      inView: (view) => pulls.filter((p) => p.view === view),
      find: (id) => pulls.find((p) => p.id === id),
      submitted,
      submit,
      viewed,
      toggleViewed,
      drafts,
      addDraft,
      removeDraft,
    }),
    [pulls, submitted, submit, viewed, toggleViewed, drafts, addDraft, removeDraft],
  );

  return <Context.Provider value={store}>{children}</Context.Provider>;
}

export function useStore(): Store {
  const store = useContext(Context);
  if (!store) throw new Error("useStore outside MockStore");
  return store;
}
