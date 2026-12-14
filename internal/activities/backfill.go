package activities

import (
	"context"
	"errors"
	"strings"
	"time"

	"go.temporal.io/sdk/activity"

	"github.com/donaldgifford/lore/internal/github/read"
	"github.com/donaldgifford/lore/internal/store"
	"github.com/donaldgifford/lore/internal/store/db"
	"github.com/donaldgifford/lore/internal/workflows"
)

// A backfill's phases. Its cursor in the store is "<phase>|<cursor>".
//
// Pull requests are paged most recently updated first, and one that is
// touched while the backfill runs jumps to the front, past the cursor.
// Webhooks keep its state current, but not what was written on it before
// lore was listening. So after the open and the closed pull requests,
// the tail phase reads again from the front down to the time the
// backfill began, which is everything that jumped.
const (
	phaseOpen   = "open"
	phaseClosed = "closed"
	phaseTail   = "tail"
)

// backfillPageSize is how many pull requests one page reads. Each also
// costs up to three REST listings.
const backfillPageSize = 20

// BackfillPage reads one page of a repository's pull requests into the
// store, with everything written on each, and saves the cursor. The
// cursor is saved only after the page is applied, so a page that fails
// part way is read again, and applying it again changes nothing.
func (a *Activities) BackfillPage(ctx context.Context, in *workflows.BackfillInput) (*workflows.BackfillResult, error) {
	res := new(workflows.BackfillResult)
	state, repo, done, err := a.backfillState(ctx, in.RepoID)
	if err != nil || done {
		res.Done = done
		return res, err
	}
	inst, gone, err := a.open(ctx, in.InstallationID)
	if err != nil || gone {
		res.Done = gone
		return res, err
	}
	if state.StartedAt.IsZero() {
		// The start time has to be on record before the first read: the
		// tail phase reads back to it.
		if state, err = a.beginBackfill(ctx, in.RepoID); err != nil {
			return nil, err
		}
	}

	phase, cursor := splitCursor(state.Cursor)
	job := recording{
		inst: inst, repo: &repo, source: store.SourceBackfill, deep: true,
		key: eventKey(ctx, store.SourceBackfill), usage: &res.Usage, observedAt: a.now(),
	}
	page, reached, err := a.recordPage(ctx, &job, phase, cursor, state.StartedAt, &res.Threads)
	gone, err = a.settle(inst.ID, inst.client, &res.Usage, err)
	if err != nil || gone || !res.RetryAt.IsZero() {
		res.Done = gone
		return res, err
	}

	next := advance(phase, page, reached)
	if err := a.store.SaveRepoSync(ctx, in.RepoID, next); err != nil {
		return nil, err
	}
	res.Done = next.State == store.BackfillDone
	return res, nil
}

// backfillState reads where a repository's backfill has got to. done is
// true when there is nothing left to read: the backfill finished, or the
// repository is gone or no longer one lore syncs.
func (a *Activities) backfillState(ctx context.Context, repoID int64) (state store.RepoSync, repo db.Repo, done bool, err error) {
	if state, err = a.store.RepoSync(ctx, repoID); err != nil {
		return state, repo, false, err
	}
	repo, err = a.store.Repo(ctx, repoID)
	switch {
	case errors.Is(err, store.ErrNotFound):
		return state, repo, true, nil
	case err != nil:
		return state, repo, false, err
	}
	return state, repo, state.State == store.BackfillDone || !syncable(&repo), nil
}

// recordPage reads one page of pull requests and records the ones the
// phase wants, counting them in threads. reached is true when the phase
// has read as far back as it goes.
func (a *Activities) recordPage(
	ctx context.Context, job *recording, phase, cursor string, started time.Time, threads *int,
) (page read.Page, reached bool, err error) {
	snaps, page, cost, err := job.inst.client.Pulls(ctx, job.repo.OwnerLogin, job.repo.Name, states(phase), backfillPageSize, cursor)
	a.spent(job.usage, opPulls, cost)
	if err != nil {
		return page, false, err
	}
	for i := range snaps {
		skip, reached := a.past(phase, snaps[i].Thread, started)
		if reached {
			return page, true, nil
		}
		if skip {
			continue
		}
		if _, err := a.record(ctx, job, &snaps[i]); err != nil {
			return page, false, err
		}
		*threads++
		activity.RecordHeartbeat(ctx, *threads)
	}
	return page, false, nil
}

// beginBackfill records that a repository's backfill has begun.
func (a *Activities) beginBackfill(ctx context.Context, repoID int64) (store.RepoSync, error) {
	begin := store.RepoSync{State: store.BackfillRunning, Cursor: joinCursor(phaseOpen, "")}
	if err := a.store.SaveRepoSync(ctx, repoID, begin); err != nil {
		return store.RepoSync{}, err
	}
	return a.store.RepoSync(ctx, repoID)
}

// past decides what a phase does with a pull request. reached is true
// when the phase has read as far back as it goes: pages are ordered by
// update time, so everything after is older still. skip is true for one
// the phase passes over.
func (a *Activities) past(phase string, t *store.ThreadSynced, startedAt time.Time) (skip, reached bool) {
	since := a.cfg.Sync.BackfillSince
	switch phase {
	case phaseClosed:
		if since.IsZero() {
			return false, false
		}
		if t.UpdatedAt.Before(since) {
			return false, true
		}
		// Updated since, but closed before: a late comment on an old
		// pull request does not bring it in.
		return t.ClosedAt != nil && t.ClosedAt.Before(since), false
	case phaseTail:
		return false, t.UpdatedAt.Before(startedAt)
	default:
		return false, false
	}
}

// states is the pull request states a phase reads: all of them for the
// tail.
func states(phase string) []string {
	switch phase {
	case phaseOpen:
		return []string{read.PullOpen}
	case phaseClosed:
		return []string{read.PullClosed, read.PullMerged}
	default:
		return nil
	}
}

// advance is where the backfill carries on from after a page: the next
// page of the phase, the start of the next phase, or done.
func advance(phase string, page read.Page, reached bool) store.RepoSync {
	if page.HasNext && !reached {
		return store.RepoSync{State: store.BackfillRunning, Cursor: joinCursor(phase, page.EndCursor)}
	}
	switch phase {
	case phaseOpen:
		return store.RepoSync{State: store.BackfillRunning, Cursor: joinCursor(phaseClosed, "")}
	case phaseClosed:
		return store.RepoSync{State: store.BackfillRunning, Cursor: joinCursor(phaseTail, "")}
	default:
		return store.RepoSync{State: store.BackfillDone}
	}
}

func joinCursor(phase, cursor string) string { return phase + "|" + cursor }

// splitCursor reads a saved cursor. An empty one is the beginning.
func splitCursor(s string) (phase, cursor string) {
	phase, cursor, ok := strings.Cut(s, "|")
	if !ok || phase == "" {
		return phaseOpen, ""
	}
	return phase, cursor
}
