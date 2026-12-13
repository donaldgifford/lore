package activities

import (
	"context"
	"fmt"

	"go.temporal.io/sdk/activity"

	"github.com/donaldgifford/lore/internal/config"
	"github.com/donaldgifford/lore/internal/github/wire"
	"github.com/donaldgifford/lore/internal/store"
	"github.com/donaldgifford/lore/internal/store/db"
	"github.com/donaldgifford/lore/internal/workflows"
)

// ReconcileScope makes the store's record of an installation's
// repositories match GitHub's list and lore.hcl's scope blocks. It
// appends an event only for a repository that differs: one that is new,
// changed, moved in or out of scope, or gone from the list. Then it
// starts the backfill of every in-scope repository that has not finished
// one, which is how a repository entering scope gets its history.
func (a *Activities) ReconcileScope(ctx context.Context, in *workflows.ReconcileInput) (*workflows.ReconcileResult, error) {
	res := new(workflows.ReconcileResult)
	inst, gone, err := a.open(ctx, in.InstallationID)
	if err != nil || gone {
		res.Gone = gone
		return res, err
	}

	observedAt := a.now()
	listed, err := listRepos(ctx, inst)
	res.Gone, err = a.settle(inst.ID, inst.client, &res.Usage, err)
	if err != nil || res.Gone || !res.RetryAt.IsZero() {
		return res, err
	}

	held, err := a.store.InstallationRepos(ctx, inst.ID)
	if err != nil {
		return nil, err
	}
	key := eventKey(ctx, store.SourceSync)
	events := a.scopeEvents(inst.ID, listed, held)
	for i := range events {
		repoID := repoOf(events[i].Mutation)
		events[i].Key = fmt.Sprintf("%s:repo:%d", key, repoID)
		events[i].Source = store.SourceSync
		events[i].InstallationID = inst.ID
		events[i].ObservedAt = observedAt
	}
	if len(events) > 0 {
		if _, err := a.store.AppendAndApply(ctx, events...); err != nil {
			return nil, err
		}
	}
	res.Changed = len(events)

	pending, err := a.store.UnfinishedBackfills(ctx, inst.ID)
	if err != nil {
		return nil, err
	}
	for _, repoID := range pending {
		if err := a.start.Backfill(ctx, inst.ID, repoID); err != nil {
			return nil, err
		}
	}
	res.Backfills = len(pending)
	return res, nil
}

// listRepos reads every repository the installation covers.
func listRepos(ctx context.Context, inst *installation) ([]wire.Repository, error) {
	var all []wire.Repository
	for page := 1; page != 0; {
		repos, next, err := inst.client.Repositories(ctx, page)
		if err != nil {
			return nil, err
		}
		all = append(all, repos...)
		page = next
		activity.RecordHeartbeat(ctx, len(all))
	}
	return all, nil
}

// scopeEvents is the difference between GitHub's list and the store's:
// an upsert for each listed repository the store holds differently or
// not at all, and a removal for each it holds that is no longer listed.
func (a *Activities) scopeEvents(installationID int64, listed []wire.Repository, held []db.Repo) []store.Event {
	known := make(map[int64]*db.Repo, len(held))
	for i := range held {
		known[held[i].ID] = &held[i]
	}
	var events []store.Event
	for i := range listed {
		r := &listed[i]
		want := r.Store(installationID, a.cfg.InScope(config.Repo{
			Owner: r.Owner.Login, Name: r.Name, Archived: r.Archived, Fork: r.Fork,
		}))
		old, ok := known[r.ID]
		delete(known, r.ID)
		if ok && sameRepo(old, &want) {
			continue
		}
		events = append(events, store.Event{Mutation: &store.RepoUpserted{Repo: want}})
	}
	// What is left was not listed. held is in id order, so the events
	// are too.
	for i := range held {
		if _, left := known[held[i].ID]; left {
			events = append(events, store.Event{Mutation: &store.RepoRemoved{ID: held[i].ID}})
		}
	}
	return events
}

func sameRepo(old *db.Repo, want *store.Repo) bool {
	return old.OwnerID == want.Owner.ID && old.OwnerLogin == want.Owner.Login && old.Name == want.Name &&
		old.InstallationID == want.InstallationID && old.Private == want.Private && old.Archived == want.Archived &&
		old.Fork == want.Fork && old.DefaultBranch == want.DefaultBranch && old.InScope == want.InScope
}

func repoOf(m store.Mutation) int64 {
	switch m := m.(type) {
	case *store.RepoUpserted:
		return m.Repo.ID
	case *store.RepoRemoved:
		return m.ID
	default:
		return 0
	}
}
