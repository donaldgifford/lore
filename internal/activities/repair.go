package activities

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"time"

	"go.temporal.io/sdk/activity"

	"github.com/donaldgifford/lore/internal/github/read"
	"github.com/donaldgifford/lore/internal/observability"
	"github.com/donaldgifford/lore/internal/platform/github"
	"github.com/donaldgifford/lore/internal/store"
	"github.com/donaldgifford/lore/internal/store/db"
	"github.com/donaldgifford/lore/internal/workflows"
)

// organization is the account type of an organisation's installation.
const organization = "Organization"

// DiscoverInstallations lists the app's installations and makes the
// store's record of them match: an event for each that is new or
// changed, and a removal for each the store holds that GitHub no longer
// lists. This is what finds an installation whose installation event
// never arrived. It returns the installations that have a scope block,
// which are the ones worth repairing.
func (a *Activities) DiscoverInstallations(ctx context.Context, in *workflows.RepairInput) (*workflows.Discovered, error) {
	app, err := a.gh.App(in.App)
	if err != nil {
		return nil, a.appError(err)
	}
	observedAt := a.now()
	listed, err := app.ListInstallations(ctx)
	if err != nil {
		return nil, a.appError(err)
	}
	held, err := a.heldInstallations(ctx, in.App)
	if err != nil {
		return nil, err
	}

	out := new(workflows.Discovered)
	var events []store.Event
	key := eventKey(ctx, store.SourceSync)
	event := func(id int64, m store.Mutation) {
		events = append(events, store.Event{
			Key: fmt.Sprintf("%s:installation:%d", key, id), Source: store.SourceSync,
			InstallationID: id, ObservedAt: observedAt, Mutation: m,
		})
	}
	for i := range listed {
		l := &listed[i]
		old, ok := held[l.ID]
		delete(held, l.ID)
		if !ok || !sameInstallation(&old, l) {
			event(l.ID, &store.InstallationUpserted{Installation: storeInstallation(in.App, l)})
		}
		if scope, ok := a.cfg.Scope(l.Account); ok && scope.App == in.App {
			out.Installations = append(out.Installations, workflows.FoundInstallation{
				ID: l.ID, Account: l.Account, Organization: l.AccountType == organization, Suspended: !l.SuspendedAt.IsZero(),
			})
		}
	}
	gone := make([]int64, 0, len(held))
	for id := range held {
		gone = append(gone, id)
	}
	slices.Sort(gone)
	for _, id := range gone {
		event(id, &store.InstallationRemoved{ID: id})
	}
	if len(events) > 0 {
		if _, err := a.store.AppendAndApply(ctx, events...); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// heldInstallations returns the installations of an app the store holds
// as present, by id.
func (a *Activities) heldInstallations(ctx context.Context, app string) (map[int64]db.Installation, error) {
	rows, err := a.store.Installations(ctx)
	if err != nil {
		return nil, err
	}
	held := make(map[int64]db.Installation, len(rows))
	for i := range rows {
		if rows[i].App == app {
			held[rows[i].ID] = rows[i]
		}
	}
	return held, nil
}

func sameInstallation(old *db.Installation, l *github.Installation) bool {
	suspended := old.SuspendedAt != nil
	return old.AccountID == l.AccountID && old.AccountLogin == l.Account && old.AccountType == l.AccountType &&
		old.RepositorySelection == l.RepositorySelection && suspended == !l.SuspendedAt.IsZero()
}

func storeInstallation(app string, l *github.Installation) store.Installation {
	out := store.Installation{
		ID:                  l.ID,
		App:                 app,
		Account:             store.User{ID: l.AccountID, Login: l.Account, Type: l.AccountType},
		RepositorySelection: l.RepositorySelection,
	}
	if !l.SuspendedAt.IsZero() {
		at := l.SuspendedAt
		out.SuspendedAt = &at
	}
	return out
}

// appError sorts an error of a call made as the App itself. There is no
// lease to give back, so a rate limit is simply retried by the
// activity's policy.
func (a *Activities) appError(err error) error {
	_, err = a.settle(0, nil, new(workflows.Usage), err)
	return err
}

const (
	// hookDeliveryWindow is how long GitHub keeps deliveries.
	hookDeliveryWindow = 3 * 24 * time.Hour
	// hookDeliveriesPerPage is GitHub's largest page.
	hookDeliveriesPerPage = 100
	// maxDeliveryAttempts is how many attempts of one delivery lore
	// lets fail before it stops asking for another. Each redelivery is a
	// new attempt, so without a bound a delivery that can never succeed
	// would be asked for forever.
	maxDeliveryAttempts = 5
)

// RedeliverFailed asks GitHub to send again the app's webhook deliveries
// whose last attempt got no answer or a 5xx: what ingest was down for, or
// could not record. A 4xx is not asked for again, since the same request
// would get the same answer.
//
// It reads the deliveries newer than the last pass's mark. The mark
// stops short of a delivery that is still failing, so its attempts stay
// in view and can be counted.
func (a *Activities) RedeliverFailed(ctx context.Context, in *workflows.RepairInput) (*workflows.Redelivered, error) {
	// GitHub can take longer than the heartbeat timeout to answer one
	// page of deliveries, and each redelivery is a call of its own, so a
	// heartbeat between steps is not enough: the first two repair runs
	// of the first deployment timed out here.
	stop := keepAlive(ctx)
	defer stop()

	app, err := a.gh.App(in.App)
	if err != nil {
		return nil, a.appError(err)
	}
	held, err := a.heldInstallations(ctx, in.App)
	if err != nil {
		return nil, err
	}
	after, err := a.deliveryMark(ctx, held)
	if err != nil {
		return nil, err
	}

	oldest := a.now().Add(-hookDeliveryWindow)
	var attempts []github.HookDelivery
	for cursor, done := "", false; !done; {
		page, next, err := app.ListHookDeliveries(ctx, cursor, hookDeliveriesPerPage)
		if err != nil {
			return nil, a.appError(err)
		}
		done = next == ""
		for i := range page {
			if page[i].ID <= after || page[i].DeliveredAt.Before(oldest) {
				done = true
				break
			}
			attempts = append(attempts, page[i])
		}
		cursor = next
		activity.RecordHeartbeat(ctx, len(attempts))
	}

	out := &workflows.Redelivered{Read: len(attempts)}
	mark := after
	for i := range attempts {
		mark = max(mark, attempts[i].ID)
	}
	again := failing(attempts)
	for i := range again {
		d := &again[i]
		if err := app.RedeliverHook(ctx, d.last.ID); err != nil {
			return nil, a.appError(err)
		}
		out.Redelivered++
		mark = min(mark, d.first.ID-1)
		a.log.InfoContext(
			ctx,
			"asked for a failed delivery again",
			observability.FieldApp,
			in.App,
			observability.FieldDeliveryID,
			d.last.GUID,
			observability.FieldEvent,
			d.last.Event,
			"status_code",
			d.last.StatusCode,
		)
	}
	for id := range held {
		if err := a.store.SaveLastDelivery(ctx, id, mark); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// keepAliveEvery is how often keepAlive heartbeats: well inside the
// heartbeat timeout of the activities that use it.
const keepAliveEvery = 15 * time.Second

// keepAlive heartbeats in the background until the function it returns
// is called, for an activity whose single steps can outlast the
// heartbeat timeout. The activity is still bounded by its start-to-close
// timeout, and still learns of a cancellation through ctx.
func keepAlive(ctx context.Context) (stop func()) {
	done := make(chan struct{})
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		t := time.NewTicker(keepAliveEvery)
		defer t.Stop()
		for {
			select {
			case <-done:
				return
			case <-ctx.Done():
				return
			case <-t.C:
				activity.RecordHeartbeat(ctx)
			}
		}
	}()
	return func() {
		close(done)
		<-stopped
	}
}

// deliveryMark is the delivery id the last pass read up to: the lowest
// any of the app's installations has on record, so an installation that
// is new to lore gets the whole window read for it.
func (a *Activities) deliveryMark(ctx context.Context, held map[int64]db.Installation) (int64, error) {
	mark, first := int64(0), true
	for id := range held {
		s, err := a.store.InstallationSync(ctx, id)
		if err != nil {
			return 0, err
		}
		if first || s.LastDeliveryID < mark {
			mark, first = s.LastDeliveryID, false
		}
	}
	return mark, nil
}

// failed is one delivery whose newest attempt failed: its oldest and
// newest attempts in view.
type failed struct {
	first, last github.HookDelivery
}

// failing groups attempts by delivery and returns the deliveries worth
// asking for again, oldest first.
func failing(attempts []github.HookDelivery) []failed {
	byGUID := make(map[string][]github.HookDelivery)
	for i := range attempts {
		byGUID[attempts[i].GUID] = append(byGUID[attempts[i].GUID], attempts[i])
	}
	var out []failed
	for _, group := range byGUID {
		slices.SortFunc(group, func(x, y github.HookDelivery) int { return cmp.Compare(x.ID, y.ID) })
		last := group[len(group)-1]
		retryable := last.StatusCode == 0 || last.StatusCode >= 500
		if retryable && len(group) < maxDeliveryAttempts {
			out = append(out, failed{first: group[0], last: last})
		}
	}
	slices.SortFunc(out, func(x, y failed) int { return cmp.Compare(x.first.ID, y.first.ID) })
	return out
}

const (
	// repairMargin is how far behind the clock a repair stops, so that a
	// change GitHub's search has not indexed yet is left to the next run.
	repairMargin = time.Minute
	// repairOverlap is how far before the last run's mark the next one
	// starts, for the same reason.
	repairOverlap = 5 * time.Minute
	// firstRepairLookback is how far back the first repair of an
	// installation looks. Before that, backfill is what filled the
	// store.
	firstRepairLookback = 24 * time.Hour
	// searchPage is the largest page of a search.
	searchPage = 100
	// maxSameSecondPages bounds paging through the threads updated in
	// one and the same second.
	maxSameSecondPages = 10
	// versionsChunk is how many threads are compared with the store in
	// one query.
	versionsChunk = 500
)

// FindStaleThreads finds the pull requests and issues GitHub changed since the last
// successful repair and hints the SyncThread of each one the store is
// behind on. The hints are deep: after an outage the comments made
// during it are as missing as the state.
//
// The mark moves forward only when every window was searched and every
// hint was accepted. That is safe because a SyncThread never gives up on
// a hint it has taken.
func (a *Activities) FindStaleThreads(ctx context.Context, in *workflows.RepairInstallationInput) (*workflows.StaleResult, error) {
	res := new(workflows.StaleResult)
	inst, gone, err := a.open(ctx, in.InstallationID)
	if err != nil || gone {
		return res, err
	}
	state, err := a.store.InstallationSync(ctx, inst.ID)
	if err != nil {
		return nil, err
	}
	now := a.now()
	through := now.Add(-repairMargin).Truncate(time.Second)
	from := state.RepairedThrough.Add(-repairOverlap)
	if state.RepairedThrough.IsZero() {
		from = through.Add(-firstRepairLookback)
	}

	changed, err := a.changedThreads(ctx, inst, &res.Usage, from, through)
	res.Searched = len(changed)
	var stale []read.Updated
	if err == nil {
		stale, err = a.behind(ctx, inst.ID, changed)
	}
	for i := 0; err == nil && i < len(stale); i++ {
		t := &stale[i]
		err = a.start.SyncThread(ctx,
			store.ThreadRef{InstallationID: inst.ID, RepoID: t.Repo.ID, Owner: t.Repo.Owner, Repo: t.Repo.Name, Number: t.Number},
			&workflows.Hint{Class: workflows.ClassRepair, Deep: true, At: now, Issue: t.Issue})
		activity.RecordHeartbeat(ctx, i)
	}
	res.Stale = len(stale)

	_, err = a.settle(inst.ID, inst.client, &res.Usage, err)
	if err != nil || !res.RetryAt.IsZero() {
		msg := "github asked the installation to slow down"
		if err != nil {
			msg = err.Error()
		}
		if serr := a.store.SaveRepair(ctx, inst.ID, store.InstallationSync{}, msg); serr != nil {
			a.log.WarnContext(ctx, "record failed repair", observability.FieldInstallationID, inst.ID, observability.FieldError, serr)
		}
		return res, err
	}
	if err := a.store.SaveRepair(ctx, inst.ID, store.InstallationSync{RepairedThrough: through}, ""); err != nil {
		return nil, err
	}
	return res, nil
}

// changedThreads searches for the account's pull requests and issues
// updated between from and through, oldest first. One search finds both,
// so issues cost the repair no more queries than their own results.
//
// GitHub serves at most 1,000 results of a search, whatever the paging,
// so a long outage in a busy account cannot be read as one query. Each
// query asks for one page. If there is more, the next query starts at
// the update time of the last result: the window is cut where the data
// is, and no query ever reaches the cap. Only when more than a page of
// threads share one second is that second paged through.
func (a *Activities) changedThreads(
	ctx context.Context, inst *installation, u *workflows.Usage, from, through time.Time,
) ([]read.Updated, error) {
	seen := make(map[store.ThreadKey]int)
	var out []read.Updated
	add := func(page []read.Updated) {
		for i := range page {
			k := store.ThreadKey{RepoID: page[i].Repo.ID, Number: page[i].Number}
			if at, ok := seen[k]; ok {
				out[at] = page[i]
				continue
			}
			seen[k] = len(out)
			out = append(out, page[i])
		}
	}

	for {
		q := fmt.Sprintf("user:%s updated:%s..%s sort:updated-asc",
			inst.AccountLogin, from.UTC().Format(time.RFC3339), through.UTC().Format(time.RFC3339))
		cursor := ""
		for pages := 0; ; pages++ {
			res, cost, err := inst.client.UpdatedThreads(ctx, q, searchPage, cursor)
			a.spent(u, opUpdatedThreads, cost)
			if err != nil {
				return out, err
			}
			add(res.Threads)
			activity.RecordHeartbeat(ctx, len(out))
			if !res.Page.HasNext || len(res.Threads) == 0 {
				return out, nil
			}
			if last := res.Threads[len(res.Threads)-1].UpdatedAt.Truncate(time.Second); last.After(from) {
				from = last
				break
			}
			if pages >= maxSameSecondPages {
				return out, fmt.Errorf("%w: more than %d threads of %s were updated at %s",
					github.ErrPermanent, maxSameSecondPages*searchPage, inst.AccountLogin, from.UTC().Format(time.RFC3339))
			}
			cursor = res.Page.EndCursor
		}
	}
}

// behind returns the changed threads lore should have and does not, or
// has an older version of: those in a repository that is in scope whose
// stored update time is missing or earlier than GitHub's.
func (a *Activities) behind(ctx context.Context, installationID int64, changed []read.Updated) ([]read.Updated, error) {
	repos, err := a.store.InstallationRepos(ctx, installationID)
	if err != nil {
		return nil, err
	}
	inScope := make(map[int64]bool, len(repos))
	for i := range repos {
		inScope[repos[i].ID] = repos[i].InScope
	}
	var ours []read.Updated
	for i := range changed {
		if inScope[changed[i].Repo.ID] {
			ours = append(ours, changed[i])
		}
	}

	var stale []read.Updated
	for chunk := range slices.Chunk(ours, versionsChunk) {
		keys := make([]store.ThreadKey, 0, len(chunk))
		for i := range chunk {
			keys = append(keys, store.ThreadKey{RepoID: chunk[i].Repo.ID, Number: chunk[i].Number})
		}
		held, err := a.store.ThreadVersions(ctx, keys)
		if err != nil {
			return nil, err
		}
		for i := range chunk {
			at, ok := held[keys[i]]
			if !ok || at.Before(chunk[i].UpdatedAt) {
				stale = append(stale, chunk[i])
			}
		}
	}
	return stale, nil
}

// RefreshTeams makes the store's record of an organisation's teams and
// their members match GitHub's. Like ReconcileScope it appends only
// what differs.
func (a *Activities) RefreshTeams(ctx context.Context, in *workflows.RepairInstallationInput) (*workflows.TeamsResult, error) {
	res := new(workflows.TeamsResult)
	inst, gone, err := a.open(ctx, in.InstallationID)
	if err != nil || gone {
		return res, err
	}
	observedAt := a.now()
	mutations, err := a.teamChanges(ctx, inst)
	if _, err = a.settle(inst.ID, inst.client, &res.Usage, err); err != nil || !res.RetryAt.IsZero() {
		return res, err
	}
	if len(mutations) == 0 {
		return res, nil
	}
	key := eventKey(ctx, store.SourceSync)
	events := make([]store.Event, 0, len(mutations))
	for i, m := range mutations {
		events = append(events, store.Event{
			Key: fmt.Sprintf("%s:team:%d", key, i), Source: store.SourceSync,
			InstallationID: inst.ID, ObservedAt: observedAt, Mutation: m,
		})
	}
	if _, err := a.store.AppendAndApply(ctx, events...); err != nil {
		return nil, err
	}
	res.Changed = len(events)
	return res, nil
}

// teamChanges lists the organisation's teams and members and returns
// the mutations that bring the store in line.
func (a *Activities) teamChanges(ctx context.Context, inst *installation) ([]store.Mutation, error) {
	rows, err := a.store.Teams(ctx, inst.AccountID)
	if err != nil {
		return nil, err
	}
	held := make(map[int64]db.Team, len(rows))
	for i := range rows {
		held[rows[i].ID] = rows[i]
	}

	var out []store.Mutation
	for page := 1; page != 0; {
		teams, next, err := inst.client.Teams(ctx, inst.AccountLogin, page)
		if err != nil {
			return nil, err
		}
		for i := range teams {
			team := teams[i].Store(inst.AccountID)
			old, ok := held[team.ID]
			delete(held, team.ID)
			if !ok || old.Slug != team.Slug || old.Name != team.Name {
				out = append(out, &store.TeamUpserted{Team: team})
			}
			set, changed, err := a.memberChange(ctx, inst, &team, ok)
			if err != nil {
				return nil, err
			}
			if changed {
				out = append(out, set)
			}
			activity.RecordHeartbeat(ctx, len(out))
		}
		page = next
	}
	for i := range rows {
		if _, left := held[rows[i].ID]; left {
			out = append(out, &store.TeamDeleted{ID: rows[i].ID})
		}
	}
	return out, nil
}

// memberChange lists a team's members and returns the mutation that
// replaces the stored set; changed is false when it already matches.
func (a *Activities) memberChange(
	ctx context.Context, inst *installation, team *store.Team, known bool,
) (set *store.TeamMembersSet, changed bool, err error) {
	var members []store.User
	for page := 1; page != 0; {
		users, next, err := inst.client.TeamMembers(ctx, inst.AccountLogin, team.Slug, page)
		if err != nil {
			return nil, false, err
		}
		for i := range users {
			if u := users[i].Store(); u != nil {
				members = append(members, *u)
			}
		}
		page = next
	}
	slices.SortFunc(members, func(x, y store.User) int { return cmp.Compare(x.ID, y.ID) })
	if known {
		have, err := a.store.TeamMemberIDs(ctx, team.ID)
		if err != nil {
			return nil, false, err
		}
		same := slices.EqualFunc(have, members, func(id int64, u store.User) bool { return id == u.ID })
		if same {
			return nil, false, nil
		}
	} else if len(members) == 0 {
		return nil, false, nil
	}
	return &store.TeamMembersSet{Team: *team, Members: members}, true, nil
}
