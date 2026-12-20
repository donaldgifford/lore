//go:build integration

package store_test

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/donaldgifford/lore/internal/store"
)

// indexKeys are the index rows waiting, by dedupe key.
func (e *env) indexKeys(t *testing.T) []string {
	t.Helper()
	rows, err := e.super.Query(t.Context(),
		`SELECT dedupe_key FROM outbox WHERE kind = 'index' AND done_at IS NULL ORDER BY dedupe_key`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var keys []string
	for rows.Next() {
		var k string
		if err := rows.Scan(&k); err != nil {
			t.Fatal(err)
		}
		keys = append(keys, k)
	}
	return keys
}

// indexDone marks every index row done, as IndexBatch would.
func (e *env) indexDone(t *testing.T) {
	t.Helper()
	if _, err := e.super.Exec(t.Context(),
		`UPDATE outbox SET claimed_at = now(), done_at = now() WHERE kind = 'index' AND done_at IS NULL`); err != nil {
		t.Fatal(err)
	}
}

func TestNoIndexRowsWithoutSearch(t *testing.T) {
	e := newEnv(t)
	e.appendAll(t, setup()...)
	e.appendAll(t, event("pr", 1, synced(publicRepoID, 1, 2, "h", "SUCCESS")))
	if keys := e.indexKeys(t); len(keys) != 0 {
		t.Errorf("index rows %v without WithIndex, want none", keys)
	}
}

func TestOutboxDepthCountsEveryKind(t *testing.T) {
	e := newEnv(t)
	e.writer = store.NewWriter(e.pool, store.WithIndex())
	depth, err := e.writer.OutboxDepthByKind(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(depth) != len(store.OutboxKinds) {
		t.Errorf("an empty outbox = %v, want every kind at 0", depth)
	}
	for kind, n := range depth {
		if n != 0 {
			t.Errorf("an empty outbox has %d of %s, want 0", n, kind)
		}
	}

	e.appendAll(t, setup()...)
	e.appendAll(t, event("pr", 1, synced(publicRepoID, 1, 2, "h", "SUCCESS")))
	if depth, err = e.writer.OutboxDepthByKind(t.Context()); err != nil {
		t.Fatal(err)
	}
	if depth[string(store.OutboxIndex)] == 0 || depth[string(store.OutboxSyncHead)] != 0 {
		t.Errorf("after a pull request = %v, want index work waiting and the other kinds counted", depth)
	}
}

func TestIndexRows(t *testing.T) {
	e := newEnv(t)
	e.writer = store.NewWriter(e.pool, store.WithIndex())
	e.appendAll(t, setup()...)
	if keys := e.indexKeys(t); len(keys) != 0 {
		t.Fatalf("repositories and an installation queued %v, want nothing", keys)
	}

	e.appendAll(t,
		event("pr1", 1, synced(publicRepoID, 1, 2, "h", "SUCCESS")),
		event("pr2", 1, synced(publicRepoID, 2, 2, "h", "SUCCESS")),
		event("c", 3, comment(7, publicRepoID, 1, "hello", 3)),
	)
	if got, want := e.indexKeys(t), []string{"101/1", "101/2"}; !slices.Equal(got, want) {
		t.Fatalf("index rows %v, want %v: one per thread, collapsed", got, want)
	}
	if n := e.count(t, `SELECT count(*) FROM outbox WHERE kind = 'index'`); n != 2 {
		t.Errorf("%d index rows, want the comment folded into its thread's", n)
	}

	// A stale snapshot changes nothing, and queues nothing.
	e.indexDone(t)
	e.appendAll(t, event("pr1:old", 1, synced(publicRepoID, 1, 1, "h", "SUCCESS")))
	if keys := e.indexKeys(t); len(keys) != 0 {
		t.Errorf("a stale event queued %v", keys)
	}

	// A colour change touches no document; a rename and a delete touch
	// every thread that has the label.
	e.appendAll(t, event("colour", 4, &store.LabelUpserted{RepoID: publicRepoID, Label: store.Label{Name: "bug", Color: "000000"}}))
	if keys := e.indexKeys(t); len(keys) != 0 {
		t.Errorf("a colour change queued %v", keys)
	}
	e.appendAll(t, event("rename", 5, &store.LabelUpserted{
		RepoID: publicRepoID, PreviousName: "bug", Label: store.Label{Name: "defect", Color: "000000"},
	}))
	if got, want := e.indexKeys(t), []string{"101/1", "101/2"}; !slices.Equal(got, want) {
		t.Errorf("a rename queued %v, want %v", got, want)
	}
	e.indexDone(t)
	e.appendAll(t, event("delete", 6, &store.LabelDeleted{RepoID: publicRepoID, Name: "area/api"}))
	if got, want := e.indexKeys(t), []string{"101/1", "101/2"}; !slices.Equal(got, want) {
		t.Errorf("a delete queued %v, want %v", got, want)
	}

	// A purge deletes the repository's documents by id.
	e.indexDone(t)
	e.appendAll(t,
		event("remove", 7, &store.RepoRemoved{ID: publicRepoID}),
		event("purge", 8, &store.RepoPurged{ID: publicRepoID}),
	)
	if got, want := e.indexKeys(t), []string{"101"}; !slices.Equal(got, want) {
		t.Errorf("a removal and a purge queued %v, want %v", got, want)
	}

	// The dispatcher's drain leaves index rows to IndexBatch.
	_, err := e.writer.DrainOutbox(t.Context(), 100, func(_ context.Context, r *store.OutboxRow) error {
		if r.Kind == store.OutboxIndex {
			t.Errorf("DrainOutbox offered index row %s", r.DedupeKey)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := e.indexKeys(t); len(got) != 1 {
		t.Errorf("after a drain, index rows %v, want the purge still waiting", got)
	}
}

func TestIndexSnapshot(t *testing.T) {
	e := newEnv(t)
	e.appendAll(t, setup()...)
	e.appendAll(t,
		event("pr", 1, synced(publicRepoID, 1, 2, "h", "SUCCESS")),
		event("c1", 3, comment(7, publicRepoID, 1, "hello", 3)),
		event("c2", 3, comment(8, publicRepoID, 1, "bye", 3)),
		event("c2:del", 4, &store.EntryDeleted{EntryKind: store.EntryComment, ID: 8, RepoID: publicRepoID, Number: 1}),
		event("r", 4, review(9, publicRepoID, 1, "PENDING", 4)),
	)
	snap, err := e.writer.IndexSnapshot(t.Context(), []store.IndexRef{
		{RepoID: publicRepoID, Number: 1}, {RepoID: publicRepoID, Number: 99}, {RepoID: privateRepoID},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(snap) != 1 {
		t.Fatalf("snapshot has %d threads, want the one that exists", len(snap))
	}
	th := snap[0]
	if th.Title == "" || th.Checks != "SUCCESS" || th.ReviewDecision != "REVIEW_REQUIRED" || th.Author != "alice" ||
		!slices.Equal(th.Labels, []string{"area/api", "bug"}) || !slices.Equal(th.Assignees, []string{"alice"}) ||
		!slices.Equal(th.Paths, []string{"a.go", "b.go"}) {
		t.Errorf("thread %+v", th)
	}
	gone := map[int64]bool{}
	for _, en := range th.Entries {
		gone[en.ID] = en.Gone
	}
	if len(gone) != 3 || gone[7] || !gone[8] || !gone[9] {
		t.Errorf("entries gone %v, want 7 kept and 8 (deleted) and 9 (pending) gone", gone)
	}
}

func TestSearchIndexLifecycle(t *testing.T) {
	e := newEnv(t)
	ctx := t.Context()
	if _, ok, err := store.NewHealth(e.pool).LiveSearchIndex(ctx); err != nil || ok {
		t.Fatalf("LiveSearchIndex() on a new store = %v, %v; want none", ok, err)
	}
	e.appendAll(t, setup()...)
	e.appendAll(t, event("pr1", 1, synced(publicRepoID, 1, 2, "h", "SUCCESS")))

	first, err := e.writer.BeginSearchIndex(ctx, "a", 1)
	if err != nil {
		t.Fatal(err)
	}
	if again, err := e.writer.BeginSearchIndex(ctx, "a", 1); err != nil || again != first {
		t.Errorf("BeginSearchIndex again = %+v, %v; want %+v", again, err, first)
	}
	// Written during the build: a thread, a label rename, and a purge.
	e.appendAll(t,
		event("pr2", 3, synced(publicRepoID, 2, 3, "h", "SUCCESS")),
		event("rename", 4, &store.LabelUpserted{RepoID: privateRepoID, PreviousName: "x", Label: store.Label{Name: "y"}}),
		event("pr3", 4, synced(privateRepoID, 3, 4, "h", "SUCCESS")),
		event("remove", 5, &store.RepoRemoved{ID: 555}),
		event("purge", 5, &store.RepoPurged{ID: 555}),
	)
	queued, err := e.writer.GoLive(ctx, "a")
	if err != nil {
		t.Fatal(err)
	}
	if got, want := e.indexKeys(t), []string{"101/2", "102/3", "555"}; !slices.Equal(got, want) || queued != 3 {
		t.Errorf("going live queued %d: %v, want %v: what changed since the build began, not before", queued, got, want)
	}
	if again, err := e.writer.GoLive(ctx, "a"); err != nil || again != 0 {
		t.Errorf("GoLive again = %d, %v; want nothing new queued", again, err)
	}
	live, ok, err := store.NewHealth(e.pool).LiveSearchIndex(ctx)
	if err != nil || !ok || live.Suffix != "a" || live.BuiltAt == nil {
		t.Fatalf("live = %+v, %v, %v; want a, built", live, ok, err)
	}

	if _, err := e.writer.BeginSearchIndex(ctx, "b", 1); err != nil {
		t.Fatal(err)
	}
	if _, err := e.writer.GoLive(ctx, "b"); err != nil {
		t.Fatal(err)
	}
	stale, err := e.writer.StaleSearchIndexes(ctx, time.Now().Add(time.Hour))
	if err != nil || !slices.Equal(stale, []string{"a"}) {
		t.Errorf("StaleSearchIndexes() = %v, %v; want the replaced pair", stale, err)
	}
	if stale, _ := e.writer.StaleSearchIndexes(ctx, time.Now().Add(-time.Hour)); len(stale) != 0 {
		t.Errorf("a pair replaced just now is stale already: %v", stale)
	}
	if _, err := e.writer.GoLive(ctx, "a"); err == nil {
		t.Error("a retired pair went live again")
	}
	if _, err := e.api.Exec(ctx, `UPDATE search_index SET state = 'live'`); err == nil {
		t.Error("the api role wrote search_index")
	}
}
