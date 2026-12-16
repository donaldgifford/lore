import { EmptyState } from "@donaldgifford/design-system/blocks/empty-state";
import { RouteErrorLayout } from "@donaldgifford/design-system/shell/route-error";
import { IconLoader2 } from "@tabler/icons-react";
import { createContext, type ReactNode, useCallback, useContext, useEffect, useState } from "react";

import type { components } from "./api/schema.gen";

// Me is the signed-in person, as GET /me describes them.
export type Me = components["schemas"]["Me"];

// SessionSource is how the app finds out who is signed in and sends
// them to sign in or out. The browser's is browserSession; tests supply
// their own.
export interface SessionSource {
  // initial is someone already known to be signed in: no first load.
  initial?: Me;
  // load answers who is signed in, or undefined for nobody.
  load: () => Promise<Me | undefined>;
  // signIn sends the browser to GitHub and back to where it is now.
  signIn: () => void;
  // signOut ends the session and leaves for the signed-out page.
  signOut: () => void;
}

export const loginPath = "/auth/github/login";
export const logoutPath = "/auth/logout";

// browserSession talks to the BFF: the session is its cookie, which this
// code can neither read nor needs to.
export const browserSession: SessionSource = {
  load: async () => {
    const res = await fetch("/api/v1/me", { headers: { accept: "application/json" } });
    if (res.status === 401) {
      return undefined;
    }
    if (!res.ok) {
      throw new Error(`lore answered ${res.status} when asked who is signed in`);
    }
    return (await res.json()) as Me;
  },
  signIn: () => {
    const here = `${window.location.pathname}${window.location.search}`;
    window.location.assign(`${loginPath}?return_to=${encodeURIComponent(here)}`);
  },
  // A form, not fetch: the browser follows the answer to the signed-out
  // page, and a same-origin form POST carries the Origin the BFF checks.
  signOut: () => {
    const form = document.createElement("form");
    form.method = "post";
    form.action = logoutPath;
    document.body.append(form);
    form.submit();
  },
};

const SourceContext = createContext<SessionSource>(browserSession);
const MeContext = createContext<Me | undefined>(undefined);

// useSessionSource is where the session comes from, for a page outside
// the gate that wants to know who, if anyone, is signed in.
export function useSessionSource(): SessionSource {
  return useContext(SourceContext);
}

// SessionProvider replaces where the session comes from.
export function SessionProvider({ source, children }: { source: SessionSource; children: ReactNode }) {
  return <SourceContext.Provider value={source}>{children}</SourceContext.Provider>;
}

// useMe is the signed-in person. It is only called under SessionGate.
export function useMe(): Me {
  const me = useContext(MeContext);
  if (!me) {
    throw new Error("useMe: nobody is signed in here");
  }
  return me;
}

// useSignOut is the action behind "Sign out".
export function useSignOut(): () => void {
  return useContext(SourceContext).signOut;
}

type State = { status: "loading" } | { status: "signed-in"; me: Me } | { status: "nobody" } | { status: "error"; message: string };

// SessionGate renders its children for a signed-in person and sends
// anyone else to sign in. Nothing under it runs without a person.
export function SessionGate({ children }: { children: ReactNode }) {
  const source = useContext(SourceContext);
  const [state, setState] = useState<State>(source.initial ? { status: "signed-in", me: source.initial } : { status: "loading" });
  const [attempt, setAttempt] = useState(0);

  useEffect(() => {
    if (source.initial && attempt === 0) {
      return;
    }
    let current = true;
    source.load().then(
      (me) => {
        if (current) {
          setState(me ? { status: "signed-in", me } : { status: "nobody" });
        }
      },
      (err: unknown) => {
        if (current) {
          setState({ status: "error", message: err instanceof Error ? err.message : String(err) });
        }
      },
    );
    return () => {
      current = false;
    };
  }, [source, attempt]);

  const nobody = state.status === "nobody";
  useEffect(() => {
    if (nobody) {
      source.signIn();
    }
  }, [nobody, source]);

  const retry = useCallback(() => {
    setState({ status: "loading" });
    setAttempt((n) => n + 1);
  }, []);

  switch (state.status) {
    case "signed-in":
      return <MeContext.Provider value={state.me}>{children}</MeContext.Provider>;
    case "error":
      return (
        <div className="p-6">
          <RouteErrorLayout title="lore is unavailable" message={state.message} onRetry={retry} />
        </div>
      );
    default:
      return (
        <div role="status" className="grid min-h-svh place-items-center">
          <EmptyState icon={IconLoader2} title={nobody ? "Signing you in" : "Loading"} description={nobody ? "Taking you to GitHub." : undefined} />
        </div>
      );
  }
}
