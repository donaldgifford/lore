//go:build integration

package store_test

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/donaldgifford/lore/internal/store"
)

func hinted(key string, repoID int64, number, updated int) store.Event {
	e := event(key, updated, &store.ThreadHinted{Thread: thread(repoID, number, updated, "h")})
	e.Outbox = []store.OutboxItem{store.SyncThreadItem(store.ThreadRef{
		InstallationID: installationID, RepoID: repoID, Owner: org.Login, Repo: "widgets", Number: number,
	})}
	return e
}

// TestDrainOutbox: pending items for one thread are one item, an item
// that is being handed on no longer absorbs new ones, a refused item is
// offered again later, and an accepted one is done.
func TestDrainOutbox(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ctx := t.Context()
	e.appendAll(t, setup()...)
	e.appendAll(t, hinted("h1", publicRepoID, 1, 1), hinted("h2", publicRepoID, 1, 2), hinted("h3", publicRepoID, 2, 3))

	if got, err := e.writer.OutboxDepth(ctx); err != nil || got != 2 {
		t.Fatalf("OutboxDepth() = %d, %v, want 2: two hints for one thread are one item", got, err)
	}

	// A hint that commits while the first drain is still sending must
	// not vanish into the row that was already sent.
	var seen []string
	sent, err := e.writer.DrainOutbox(ctx, 10, func(_ context.Context, row *store.OutboxRow) error {
		seen = append(seen, row.DedupeKey)
		if row.DedupeKey == "101/1" {
			e.appendAll(t, hinted("h4", publicRepoID, 1, 4))
			return nil
		}
		return errors.New("temporal is down")
	})
	if err != nil || sent != 1 {
		t.Fatalf("DrainOutbox() = %d, %v, want 1 sent", sent, err)
	}
	if want := []string{"101/1", "101/2"}; !slices.Equal(seen, want) {
		t.Errorf("DrainOutbox() offered %v, want %v, oldest first", seen, want)
	}
	if got := e.count(t, `SELECT count(*) FROM outbox WHERE dedupe_key = '101/1' AND done_at IS NULL`); got != 1 {
		t.Errorf("pending items for the thread hinted during the drain = %d, want 1", got)
	}
	if got := e.count(t, `SELECT count(*) FROM outbox WHERE dedupe_key = '101/1' AND done_at IS NOT NULL`); got != 1 {
		t.Errorf("done items for that thread = %d, want 1", got)
	}

	// The refused item waits; only the new hint is offered now.
	seen = nil
	sent, err = e.writer.DrainOutbox(ctx, 10, func(_ context.Context, row *store.OutboxRow) error {
		seen = append(seen, row.DedupeKey)
		return nil
	})
	if err != nil || sent != 1 || !slices.Equal(seen, []string{"101/1"}) {
		t.Errorf("second DrainOutbox() = %d, %v, offered %v, want only the new hint", sent, err, seen)
	}
	if got := e.count(t, `SELECT count(*) FROM outbox
		WHERE dedupe_key = '101/2' AND done_at IS NULL AND attempts = 1 AND last_error = 'temporal is down' AND not_before > now()`); got != 1 {
		t.Errorf("refused item kept with its error and a later not_before = %d, want 1", got)
	}

	n, err := e.writer.DeleteDoneOutbox(ctx, time.Now().Add(time.Hour))
	if err != nil || n != 2 {
		t.Errorf("DeleteDoneOutbox() = %d, %v, want 2", n, err)
	}
}

// TestRepoEnteringScopeResetsBackfill: a repository that comes back into
// scope has its backfill state forgotten, in the transaction that brings
// it back, and one that stays in scope keeps it.
func TestRepoEnteringScopeResetsBackfill(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ctx := t.Context()
	e.appendAll(t, setup()...)

	done := store.RepoSync{State: store.BackfillDone}
	for _, id := range []int64{publicRepoID, privateRepoID} {
		if err := e.writer.SaveRepoSync(ctx, id, done); err != nil {
			t.Fatalf("SaveRepoSync(%d) = %v", id, err)
		}
	}
	// The pull requests alone are not the whole backfill.
	if got, err := e.writer.UnfinishedBackfills(ctx, installationID); err != nil || len(got) != 2 {
		t.Fatalf("UnfinishedBackfills(issues pending) = %v, %v, want both", got, err)
	}
	for _, id := range []int64{publicRepoID, privateRepoID} {
		if err := e.writer.SaveIssueSync(ctx, id, done); err != nil {
			t.Fatalf("SaveIssueSync(%d) = %v", id, err)
		}
	}
	if got, err := e.writer.UnfinishedBackfills(ctx, installationID); err != nil || len(got) != 0 {
		t.Fatalf("UnfinishedBackfills() = %v, %v, want none", got, err)
	}

	e.appendAll(t,
		// Still in scope: nothing to forget.
		event("again", 5, &store.RepoUpserted{Repo: repo(publicRepoID, "widgets", false, true)}),
		// Out, and back in.
		event("out", 6, &store.RepoUpserted{Repo: repo(privateRepoID, "secrets", true, false)}),
		event("in", 7, &store.RepoUpserted{Repo: repo(privateRepoID, "secrets", true, true)}),
	)

	if got, err := e.writer.RepoSync(ctx, publicRepoID); err != nil || got.State != store.BackfillDone {
		t.Errorf("RepoSync(stayed in scope) = %+v, %v, want done", got, err)
	}
	if got, err := e.writer.RepoSync(ctx, privateRepoID); err != nil || got.State != store.BackfillPending {
		t.Errorf("RepoSync(came back into scope) = %+v, %v, want pending", got, err)
	}
	if got, err := e.writer.IssueSync(ctx, privateRepoID); err != nil || got.State != store.BackfillPending {
		t.Errorf("IssueSync(came back into scope) = %+v, %v, want pending", got, err)
	}
	if got, err := e.writer.UnfinishedBackfills(ctx, installationID); err != nil || !slices.Equal(got, []int64{privateRepoID}) {
		t.Errorf("UnfinishedBackfills() = %v, %v, want [%d]", got, err, privateRepoID)
	}
}

// TestSyncState: the backfill cursor keeps the time it began, the repair
// mark does not move on a failed run, and neither mark moves backwards.
func TestSyncState(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ctx := t.Context()
	e.appendAll(t, setup()...)

	if got, err := e.writer.RepoSync(ctx, publicRepoID); err != nil || got != (store.RepoSync{State: store.BackfillPending}) {
		t.Fatalf("RepoSync(never backfilled) = %+v, %v, want pending", got, err)
	}
	if err := e.writer.SaveRepoSync(ctx, publicRepoID, store.RepoSync{State: store.BackfillRunning, Cursor: "open|"}); err != nil {
		t.Fatal(err)
	}
	began, err := e.writer.RepoSync(ctx, publicRepoID)
	if err != nil || began.StartedAt.IsZero() {
		t.Fatalf("RepoSync() = %+v, %v, want a start time", began, err)
	}
	if err := e.writer.SaveRepoSync(ctx, publicRepoID, store.RepoSync{State: store.BackfillRunning, Cursor: "closed|abc"}); err != nil {
		t.Fatal(err)
	}
	if got, err := e.writer.RepoSync(ctx, publicRepoID); err != nil || got.Cursor != "closed|abc" || !got.StartedAt.Equal(began.StartedAt) {
		t.Errorf("RepoSync() = %+v, %v, want the new cursor and the first start time", got, err)
	}

	through := at(60)
	if err := e.writer.SaveRepair(ctx, installationID, store.InstallationSync{RepairedThrough: through}, ""); err != nil {
		t.Fatal(err)
	}
	if err := e.writer.SaveRepair(ctx, installationID, store.InstallationSync{RepairedThrough: at(90)}, "search failed"); err != nil {
		t.Fatal(err)
	}
	for _, id := range []int64{40, 30} {
		if err := e.writer.SaveLastDelivery(ctx, installationID, id); err != nil {
			t.Fatal(err)
		}
	}
	got, err := e.writer.InstallationSync(ctx, installationID)
	if err != nil || !got.RepairedThrough.Equal(through) || got.LastDeliveryID != 40 {
		t.Errorf("InstallationSync() = %+v, %v, want through %v and delivery 40", got, err, through)
	}
	if got := e.count(t, `SELECT count(*) FROM installation_sync WHERE last_repair_error = 'search failed'`); got != 1 {
		t.Errorf("failed repair recorded = %d, want 1", got)
	}
}

// TestVersions: what the worker asks before it appends.
func TestVersions(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ctx := t.Context()
	e.appendAll(t, setup()...)
	e.appendAll(t,
		event("t1", 10, synced(publicRepoID, 1, 10, "h1", "SUCCESS")),
		event("r1", 11, review(501, publicRepoID, 1, "APPROVED", 11)),
		event("c1", 12, comment(601, publicRepoID, 1, "hello", 12)),
		event("c1-gone", 13, &store.EntryDeleted{EntryKind: store.EntryComment, ID: 601, RepoID: publicRepoID, Number: 1}),
	)

	threads, err := e.writer.ThreadVersions(ctx, []store.ThreadKey{{RepoID: publicRepoID, Number: 1}, {RepoID: publicRepoID, Number: 2}})
	if err != nil || len(threads) != 1 || !threads[store.ThreadKey{RepoID: publicRepoID, Number: 1}].Equal(at(10)) {
		t.Errorf("ThreadVersions() = %v, %v, want #1 at %v and no #2", threads, err, at(10))
	}

	entries, err := e.writer.EntryVersions(ctx, []store.EntryKey{
		{Kind: store.EntryReview, ID: 501}, {Kind: store.EntryComment, ID: 601}, {Kind: store.EntryComment, ID: 999},
	})
	if err != nil || len(entries) != 2 {
		t.Fatalf("EntryVersions() = %v, %v, want two entries", entries, err)
	}
	if got := entries[store.EntryKey{Kind: store.EntryReview, ID: 501}]; got.State != "APPROVED" || !got.UpdatedAt.Equal(at(11)) || got.Deleted {
		t.Errorf("EntryVersions()[review] = %+v, want APPROVED at %v", got, at(11))
	}
	if got := entries[store.EntryKey{Kind: store.EntryComment, ID: 601}]; !got.Deleted {
		t.Errorf("EntryVersions()[deleted comment] = %+v, want deleted", got)
	}

	heads, err := e.writer.OpenThreadsByHead(ctx, publicRepoID, "h1")
	if err != nil || !slices.Equal(heads, []int{1}) {
		t.Errorf("OpenThreadsByHead(h1) = %v, %v, want [1]", heads, err)
	}
}
