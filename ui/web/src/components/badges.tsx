import { Badge } from "@donaldgifford/design-system/components/badge";

// What the API says of a pull request (api/openapi.yaml, InboxRow).
type Checks = "passing" | "failing" | "pending";
type ReviewDecision = "approved" | "changes_requested" | "review_required";
interface Pull {
  state: "open" | "merged" | "closed";
  draft: boolean;
}

type Variant = "info" | "success" | "ignored" | "destructive" | "warning" | "muted";

// The tones follow the design: open is info, merged and approved are
// success, draft and closed are ignored, changes requested and failing
// are destructive, pending and waiting are warning.
export function StateBadge({ pull }: { pull: Pick<Pull, "state" | "draft"> }) {
  if (pull.draft) return <Badge variant="ignored">draft</Badge>;
  const variant: Record<Pull["state"], Variant> = { open: "info", merged: "success", closed: "ignored" };
  return <Badge variant={variant[pull.state]}>{pull.state}</Badge>;
}

// "none" is no checks, or none known yet: nothing to say.
export function ChecksBadge({ checks }: { checks: Checks | "none" }) {
  if (checks === "none") return null;
  const variant: Record<Checks, Variant> = { passing: "success", failing: "destructive", pending: "warning" };
  return <Badge variant={variant[checks]}>checks {checks}</Badge>;
}

export function ReviewBadge({ review }: { review: ReviewDecision | "none" }) {
  if (review === "none") return null;
  if (review === "approved") return <Badge variant="success">approved</Badge>;
  if (review === "changes_requested") return <Badge variant="destructive">changes requested</Badge>;
  return <Badge variant="muted">review required</Badge>;
}

type OwnReview = "approved" | "changes_requested" | "commented";

const ownLabel: Record<OwnReview, string> = { approved: "you approved", changes_requested: "you requested changes", commented: "you commented" };

// OwnReviewBadge is the reader's own review, which GitHub's decision for
// the branch does not say. stale is a review of a commit that is no
// longer the head: it is said, and no longer in its colour.
export function OwnReviewBadge({ state, stale }: { state: OwnReview; stale: boolean }) {
  const variant: Record<OwnReview, Variant> = { approved: "success", changes_requested: "destructive", commented: "muted" };
  return <Badge variant={stale ? "muted" : variant[state]}>{stale ? `${ownLabel[state]} an earlier commit` : ownLabel[state]}</Badge>;
}

// Delta is the size of a change, additions then deletions, in mono.
export function Delta({ additions, deletions }: { additions: number; deletions: number }) {
  return (
    <span className="font-mono text-xs tabular-nums">
      <span className="text-success">+{additions}</span> <span className="text-destructive">−{deletions}</span>
    </span>
  );
}
