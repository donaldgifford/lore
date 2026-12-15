package workflows

import (
	"slices"
	"time"

	"go.temporal.io/sdk/workflow"
)

// What one sync may spend. A plain sync is one GraphQL query, and a few
// more only for a pull request with hundreds of changed files. A deep
// one also lists everything written on the thread over REST.
var (
	costSync     = Cost{GraphQL: 10}
	costDeepSync = Cost{Core: 30, GraphQL: 10}
)

const (
	// maxRechecks is how many times a sync is repeated because GitHub
	// had not finished computing the thread's mergeability.
	maxRechecks = 2
	// recheckAfter is how long to give GitHub before reading again.
	recheckAfter = 5 * time.Second
)

// SyncThread brings one thread up to date with GitHub (ADR-0006). It is
// started by the first hint for the thread and signalled by every later
// one. Each round waits for the hints to settle, takes a lease, and
// reads the thread once, however many hints arrived. A hint that
// arrives while the read is running stays in the channel and causes
// another round, so the last read always follows the last hint. With no
// hint left the workflow ends.
//
// A read that fails is tried again, with a growing wait, for as long as
// it takes: repair relies on a hint it handed over never being dropped.
// Only an error no retry can cure fails the workflow.
func SyncThread(ctx workflow.Context, in *SyncThreadInput) error {
	hints := workflow.GetSignalChannel(ctx, HintSignal)
	leases := leaser{installationID: in.InstallationID}
	pending := in.Pending
	failures, rechecks := 0, 0

	for round := 1; ; round++ {
		pending = drainHints(hints, pending)
		if pending == nil {
			return nil
		}
		if round > maxRounds || workflow.GetInfo(ctx).GetContinueAsNewSuggested() {
			next := *in
			next.Pending = pending
			return workflow.NewContinueAsNewError(ctx, SyncThreadName, &next)
		}

		// Someone who has just acted is waiting to see it: no settling.
		wait := backoff(failures)
		if !pending.Acted {
			wait += in.Debounce
		}
		if rechecks > 0 {
			wait += recheckAfter
		}
		if err := workflow.Sleep(ctx, wait); err != nil {
			return err
		}

		// Everything hinted up to the moment the read starts is answered
		// by it, and the most urgent of those hints decides the lease.
		cur := pending
		pending = nil
		lease, err := leases.acquire(ctx, cost(cur),
			func() Class { cur = drainHints(hints, cur); return cur.Class },
			func() bool { return hints.Len() > 0 })
		if err != nil {
			return err
		}
		cur = drainHints(hints, cur)
		req := SyncThreadRequest{
			InstallationID: in.InstallationID, RepoID: in.RepoID, Number: in.Number,
			Class: cur.Class, Deep: cur.Deep, HintedAt: cur.At, Acted: cur.Acted,
			DeliveryID: cur.DeliveryID, Deliveries: cur.Deliveries,
			Links: cur.links(), Issue: cur.Issue,
		}
		var res SyncThreadResult
		err = leases.run(ctx, lease, cur.Class, SyncThreadOnceActivity, &req, &res)
		switch {
		case permanent(err):
			return err
		case err != nil:
			pending = cur
			failures++
		case res.Gone:
			return nil
		case res.Recheck && rechecks < maxRechecks:
			pending = cur
			failures = 0
			rechecks++
		default:
			failures, rechecks = 0, 0
		}
	}
}

// maxLinks bounds the traces one sync links to: a burst of hundreds of
// deliveries is still one sync, and its span does not need them all.
const maxLinks = 32

// links is every trace the hint stands for.
func (h *Hint) links() []string {
	if h.Traceparent == "" {
		return nil
	}
	return append([]string{h.Traceparent}, h.Links...)
}

func cost(h *Hint) Cost {
	if h.Deep {
		return costDeepSync
	}
	return costSync
}

// drainHints folds every waiting hint into pending: the most urgent
// class, the earliest time, and deep or acted if any was.
func drainHints(hints workflow.ReceiveChannel, pending *Hint) *Hint {
	for {
		var h Hint
		if !hints.ReceiveAsync(&h) {
			return pending
		}
		pending = mergeHints(pending, &h)
	}
}

func mergeHints(a, b *Hint) *Hint {
	if a == nil {
		out := *b
		if _, ok := policies[out.Class]; !ok {
			out.Class = ClassLive
		}
		return &out
	}
	out := *a
	if _, ok := policies[b.Class]; ok && b.Class < out.Class {
		out.Class = b.Class
	}
	out.Deep = out.Deep || b.Deep
	out.Acted = out.Acted || b.Acted
	out.Issue = out.Issue || b.Issue
	if out.At.IsZero() || (!b.At.IsZero() && b.At.Before(out.At)) {
		out.At = b.At
	}
	if out.DeliveryID == "" {
		out.DeliveryID = b.DeliveryID
	}
	out.Deliveries += b.Deliveries
	switch {
	case out.Traceparent == "":
		out.Traceparent = b.Traceparent
	case b.Traceparent != "" && len(out.Links) < maxLinks:
		out.Links = append(slices.Clip(out.Links), b.Traceparent)
	}
	return &out
}
