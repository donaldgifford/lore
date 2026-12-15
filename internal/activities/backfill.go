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

// backfillPageSize is how many threads one page reads. Each also costs
// up to three REST listings.
const backfillPageSize = 20

// pass is one of a repository's two backfills: its pull requests, then
// its issues. Each has its own state and cursor, so a repository whose
// pull requests were backfilled before lore had issues gets its issues
// without reading its pull requests again.
type pass struct {
	issues bool
	state  store.RepoSync
}

// list reads a page of the pass's threads.
func (p *pass) list(ctx context.Context, job *recording, phase, cursor string) ([]read.Snapshot, read.Page, read.Cost, error) {
	c, owner, name := job.inst.client, job.repo.OwnerLogin, job.repo.Name
	if p.issues {
		return c.Issues(ctx, owner, name, issueStates(phase), backfillPageSize, cursor)
	}
	return c.Pulls(ctx, owner, name, states(phase), backfillPageSize, cursor)
}

func (p *pass) op() string {
	if p.issues {
		return opIssues
	}
	return opPulls
}

// BackfillPage reads one page of a repository's pull requests, or once
// they are done its issues, into the store, with everything written on
// each, and saves the cursor. The cursor is saved only after the page is
// applied, so a page that fails part way is read again, and applying it
// again changes nothing.
func (a *Activities) BackfillPage(ctx context.Context, in *workflows.BackfillInput) (*workflows.BackfillResult, error) {
	res := new(workflows.BackfillResult)
	p, repo, done, err := a.backfillState(ctx, in.RepoID)
	if err != nil || done {
		res.Done = done
		return res, err
	}
	inst, gone, err := a.open(ctx, in.InstallationID)
	if err != nil || gone {
		res.Done = gone
		return res, err
	}
	if p.state.StartedAt.IsZero() {
		// The start time has to be on record before the first read: the
		// tail phase reads back to it.
		if p.state, err = a.beginBackfill(ctx, in.RepoID, p.issues); err != nil {
			return nil, err
		}
	}

	phase, cursor := splitCursor(p.state.Cursor)
	job := recording{
		inst: inst, repo: &repo, source: store.SourceBackfill, deep: true,
		key: eventKey(ctx, store.SourceBackfill), usage: &res.Usage, observedAt: a.now(),
	}
	page, reached, err := a.recordPage(ctx, &job, &p, phase, cursor, &res.Threads)
	gone, err = a.settle(inst.ID, inst.client, &res.Usage, err)
	if err != nil || gone || !res.RetryAt.IsZero() {
		res.Done = gone
		return res, err
	}

	next := advance(phase, page, reached)
	if err := a.saveBackfill(ctx, in.RepoID, p.issues, next); err != nil {
		return nil, err
	}
	// The pull requests finishing leaves the issues to read.
	res.Done = p.issues && next.State == store.BackfillDone
	return res, nil
}

func (a *Activities) saveBackfill(ctx context.Context, repoID int64, issues bool, s store.RepoSync) error {
	if issues {
		return a.store.SaveIssueSync(ctx, repoID, s)
	}
	return a.store.SaveRepoSync(ctx, repoID, s)
}

// backfillState reads where a repository's backfill has got to: the pass
// to carry on with. done is true when there is nothing left to read: both
// passes finished, or the repository is gone or no longer one lore syncs.
func (a *Activities) backfillState(ctx context.Context, repoID int64) (p pass, repo db.Repo, done bool, err error) {
	if p.state, err = a.store.RepoSync(ctx, repoID); err != nil {
		return p, repo, false, err
	}
	if p.state.State == store.BackfillDone {
		p.issues = true
		if p.state, err = a.store.IssueSync(ctx, repoID); err != nil {
			return p, repo, false, err
		}
	}
	repo, err = a.store.Repo(ctx, repoID)
	switch {
	case errors.Is(err, store.ErrNotFound):
		return p, repo, true, nil
	case err != nil:
		return p, repo, false, err
	}
	return p, repo, (p.issues && p.state.State == store.BackfillDone) || !syncable(&repo), nil
}

// recordPage reads one page of the pass's threads and records the ones
// the phase wants, counting them in threads. reached is true when the
// phase has read as far back as it goes.
func (a *Activities) recordPage(
	ctx context.Context, job *recording, p *pass, phase, cursor string, threads *int,
) (page read.Page, reached bool, err error) {
	snaps, page, cost, err := p.list(ctx, job, phase, cursor)
	a.spent(job.usage, p.op(), cost)
	if err != nil {
		return page, false, err
	}
	for i := range snaps {
		skip, reached := a.past(phase, snaps[i].Thread, p.state.StartedAt)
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

// beginBackfill records that one of a repository's backfills has begun.
func (a *Activities) beginBackfill(ctx context.Context, repoID int64, issues bool) (store.RepoSync, error) {
	begin := store.RepoSync{State: store.BackfillRunning, Cursor: joinCursor(phaseOpen, "")}
	if err := a.saveBackfill(ctx, repoID, issues, begin); err != nil {
		return store.RepoSync{}, err
	}
	if issues {
		return a.store.IssueSync(ctx, repoID)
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

// issueStates is the issue states a phase reads: all of them for the
// tail.
func issueStates(phase string) []string {
	switch phase {
	case phaseOpen:
		return []string{read.IssueOpen}
	case phaseClosed:
		return []string{read.IssueClosed}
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
