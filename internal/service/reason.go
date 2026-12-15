package service

import (
	"fmt"
	"strings"
	"time"

	"github.com/donaldgifford/lore/internal/store"
)

// GitHub's computed answers, as the projections keep them.
const (
	decisionChangesRequested = "CHANGES_REQUESTED"
	checksFailure            = "FAILURE"
	checksError              = "ERROR"
	mergeableConflicting     = "CONFLICTING"
	teamPrefix               = "team:"
	// approved is how a pull request with an approving decision reads.
	approved = "approved"
)

// reason says why a pull request is in a view, from the facts the store
// read and the time now. It is a pure function: the same facts at the
// same time give the same words.
func reason(view store.InboxView, r *store.InboxRecord, now time.Time) string {
	switch view {
	case store.ViewNeedsReview:
		from := "you"
		if r.Who != "" {
			from = "@" + r.Owner + "/" + r.Who
		}
		return "requested from " + from + ago(r.At, now)
	case store.ViewChangedSince:
		return changedSince(r)
	case store.ViewMineAttention:
		return attention(r)
	case store.ViewMineWaiting:
		return waiting(r, now)
	case store.ViewMineReady:
		if r.ChecksState == "" {
			return approved
		}
		return approved + ", checks passing"
	case store.ViewMineDrafts:
		return "draft, opened by you"
	case store.ViewDone:
		return "you " + r.What + ago(r.At, now)
	}
	return ""
}

func changedSince(r *store.InboxRecord) string {
	yours := "your review"
	switch r.What {
	case gitHubApproved:
		yours = "your approval"
	case decisionChangesRequested:
		yours = "you requested changes"
	}
	if r.HeadChangedAt == nil || r.At.IsZero() || !r.HeadChangedAt.After(r.At) {
		return "head moved after " + yours
	}
	return "head moved " + span(r.HeadChangedAt.Sub(r.At)) + " after " + yours
}

func attention(r *store.InboxRecord) string {
	var why []string
	if r.ReviewDecision == decisionChangesRequested {
		why = append(why, "changes requested")
	}
	if r.ChecksState == checksFailure || r.ChecksState == checksError {
		why = append(why, "checks failing")
	}
	if r.Mergeable == mergeableConflicting {
		why = append(why, "merge conflicts")
	}
	return strings.Join(why, ", ")
}

func waiting(r *store.InboxRecord, now time.Time) string {
	if r.Who == "" {
		return "no reviewer requested"
	}
	names := strings.Split(r.Who, ",")
	for i, n := range names {
		if team, ok := strings.CutPrefix(n, teamPrefix); ok {
			names[i] = "@" + r.Owner + "/" + team
			continue
		}
		names[i] = "@" + n
	}
	const shown = 3
	if len(names) > shown {
		names = append(names[:shown:shown], fmt.Sprintf("%d more", len(names)-shown))
	}
	out := "waiting on " + strings.Join(names, ", ")
	if r.At.IsZero() {
		return out
	}
	return out + " for " + span(now.Sub(r.At))
}

// ago is " 3d ago" for a known time, and nothing for an unknown one:
// the projections learn when something happened only from a webhook.
func ago(at, now time.Time) string {
	if at.IsZero() {
		return ""
	}
	d := now.Sub(at)
	if d < time.Minute {
		return " just now"
	}
	return " " + span(d) + " ago"
}

// span is a duration in its largest whole unit: 45m, 2h, 3d.
func span(d time.Duration) string {
	switch {
	case d < time.Minute:
		return "1m"
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d/time.Minute))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh", int(d/time.Hour))
	}
	return fmt.Sprintf("%dd", int(d/(24*time.Hour)))
}
