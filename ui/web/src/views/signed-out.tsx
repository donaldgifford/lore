import { EmptyState } from "@donaldgifford/design-system/blocks/empty-state";
import { Button } from "@donaldgifford/design-system/components/button";
import { IconLock, IconLogout } from "@tabler/icons-react";
import { Link } from "@tanstack/react-router";

import { loginPath } from "../session";

export interface SignedOutSearch {
  reason?: string;
}

export function parseSignedOutSearch(raw: Record<string, unknown>): SignedOutSearch {
  return typeof raw.reason === "string" ? { reason: raw.reason } : {};
}

// Why a sign-in did not finish, as /auth/github/callback reports it.
const REASONS: Record<string, { title: string; description: string }> = {
  "not-allowed": {
    title: "This account cannot sign in",
    description: "Your GitHub account is not on this lore's sign-in list. Ask whoever runs it to add you.",
  },
  cancelled: { title: "Sign-in cancelled", description: "You did not authorise lore on GitHub. Nothing was stored." },
  failed: { title: "Sign-in did not finish", description: "The sign-in expired or was not started here. Try again." },
  unavailable: { title: "lore could not sign you in", description: "The service did not answer. Try again in a moment." },
};

const SIGNED_OUT = { title: "You are signed out", description: "Sign in with GitHub to see your reviews." };

// SignedOutView is the one page that asks nothing of the API: where a
// sign-out lands, and where a sign-in that was refused explains itself.
export function SignedOutView({ reason }: SignedOutSearch) {
  const known = reason === undefined ? undefined : REASONS[reason];
  const { title, description } = known ?? SIGNED_OUT;
  return (
    <main className="grid min-h-svh place-items-center p-6">
      <EmptyState
        icon={known ? IconLock : IconLogout}
        title={title}
        description={description}
        action={
          // A plain link: sign-in is the BFF's route, not the router's.
          <div className="flex items-center gap-2">
            <Button size="sm" nativeButton={false} render={<a href={loginPath} />}>
              Sign in with GitHub
            </Button>
            <Button size="sm" variant="ghost" nativeButton={false} render={<Link to="/status" />}>
              lore's status
            </Button>
          </div>
        }
      />
    </main>
  );
}
