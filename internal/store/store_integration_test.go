//go:build integration

package store_test

import (
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/donaldgifford/lore/internal/store"
)

func TestMigrate(t *testing.T) {
	ctx := t.Context()
	database := server.Database(t)

	first, err := store.Migrate(ctx, database.OwnerDSN(), discard())
	if err != nil {
		t.Fatalf("Migrate() on an empty database = %v", err)
	}
	if len(first.Applied) != store.SchemaVersion || first.Version != store.SchemaVersion {
		t.Errorf("Migrate() on an empty database applied %v to version %d, want %d migrations to version %d",
			first.Applied, first.Version, store.SchemaVersion, store.SchemaVersion)
	}

	second, err := store.Migrate(ctx, database.OwnerDSN(), discard())
	if err != nil {
		t.Fatalf("Migrate() again = %v", err)
	}
	if len(second.Applied) != 0 || second.Version != store.SchemaVersion {
		t.Errorf("Migrate() again applied %v to version %d, want nothing at version %d",
			second.Applied, second.Version, store.SchemaVersion)
	}

	// Every role can open the store once it is migrated.
	for _, dsn := range []string{database.WriterDSN(), database.APIDSN()} {
		pool, err := store.Open(ctx, dsn)
		if err != nil {
			t.Errorf("Open() after Migrate = %v", err)
			continue
		}
		pool.Close()
	}
}

func TestOpenRequiresTheSchema(t *testing.T) {
	database := server.Database(t)

	// Nothing has been migrated: there is no store_meta to read.
	if pool, err := store.Open(t.Context(), database.OwnerDSN()); err == nil {
		pool.Close()
		t.Error("Open() on an unmigrated database = nil, want an error")
	}
}

func TestAppendAndApply(t *testing.T) {
	e := newEnv(t)
	ctx := t.Context()

	events := append(setup(),
		store.Event{
			Key: "sync:1", Source: store.SourceSync, InstallationID: installationID,
			ObservedAt: at(10), Mutation: synced(publicRepoID, 7, 10, "head1", "PENDING"),
			Outbox: []store.OutboxItem{store.SyncThreadItem(store.ThreadRef{
				InstallationID: installationID, RepoID: publicRepoID, Owner: "acme", Repo: "widgets", Number: 7,
			})},
		},
		event("review:1", 11, review(900, publicRepoID, 7, "APPROVED", 11)),
		event("comment:1", 12, comment(901, publicRepoID, 7, "first", 12)),
	)
	for i, got := range e.appendAll(t, events...) {
		if got != store.OutcomeApplied {
			t.Errorf("AppendAndApply(%s) = %s, want %s", events[i].Key, got, store.OutcomeApplied)
		}
	}

	set, err := e.reader.RepoSet(ctx, bob.ID, time.Now().Add(-time.Hour))
	if err != nil {
		t.Fatalf("RepoSet() = %v", err)
	}
	got, err := e.reader.Thread(ctx, set, publicRepoID, 7)
	if err != nil {
		t.Fatalf("Thread() = %v", err)
	}
	if got.Title != "Change 7 (as of 10)" || got.AuthorLogin != alice.Login || got.CommentsCount != 2 {
		t.Errorf("Thread() = title %q by %q with %d comments, want the synced thread",
			got.Title, got.AuthorLogin, got.CommentsCount)
	}
	if got.Pull.HeadSha != "head1" || got.Pull.ChecksState != "PENDING" || got.Pull.FilesHeadSha != "head1" {
		t.Errorf("Thread().Pull = head %q, checks %q, files for %q, want head1, PENDING, head1",
			got.Pull.HeadSha, got.Pull.ChecksState, got.Pull.FilesHeadSha)
	}

	entries, err := e.reader.Entries(ctx, set, publicRepoID, 7)
	if err != nil {
		t.Fatalf("Entries() = %v", err)
	}
	if len(entries) != 2 {
		t.Errorf("Entries() returned %d entries, want 2", len(entries))
	}

	for query, want := range map[string]int{
		`SELECT count(*) FROM pull_files WHERE repo_id = 101 AND number = 7`:                                  2,
		`SELECT count(*) FROM thread_labels WHERE repo_id = 101 AND number = 7`:                               2,
		`SELECT count(*) FROM thread_labels WHERE repo_id = 101 AND color <> ''`:                              2,
		`SELECT count(*) FROM review_requests WHERE repo_id = 101 AND number = 7`:                             2,
		`SELECT count(*) FROM assignees WHERE repo_id = 101 AND number = 7`:                                   1,
		`SELECT count(*) FROM users WHERE is_bot`:                                                             1,
		`SELECT count(*) FROM outbox WHERE kind = 'sync_thread' AND dedupe_key = '101/7' AND done_at IS NULL`: 1,
		`SELECT count(*) FROM events`:                                                                         len(events),
	} {
		if got := e.count(t, query); got != want {
			t.Errorf("%s = %d, want %d", query, got, want)
		}
	}
}

func TestAppendRejectsAnInvalidEvent(t *testing.T) {
	e := newEnv(t)

	tests := []struct {
		name  string
		event store.Event
	}{
		{"no key", store.Event{Source: store.SourceSync, ObservedAt: at(1), Mutation: &store.RepoRemoved{ID: 1}}},
		{"no mutation", store.Event{Key: "k", Source: store.SourceSync, ObservedAt: at(1)}},
		{"no observation time", store.Event{Key: "k", Source: store.SourceSync, Mutation: &store.RepoRemoved{ID: 1}}},
		{"no source", store.Event{Key: "k", ObservedAt: at(1), Mutation: &store.RepoRemoved{ID: 1}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := e.writer.AppendAndApply(t.Context(), tt.event)
			if !errors.Is(err, store.ErrInvalidEvent) {
				t.Errorf("AppendAndApply() = %v, want ErrInvalidEvent", err)
			}
		})
	}
	if got := e.count(t, `SELECT count(*) FROM events`); got != 0 {
		t.Errorf("events recorded = %d, want 0", got)
	}
}

// The same event applied twice leaves what applying it once did.
func TestAppendTwiceIsANoOp(t *testing.T) {
	e := newEnv(t)

	scenario := func() []store.Event {
		return append(setup(),
			event("sync:1", 10, synced(publicRepoID, 7, 10, "head1", "PENDING")),
			event("review:1", 11, review(900, publicRepoID, 7, "APPROVED", 11)),
		)
	}
	e.appendAll(t, scenario()...)
	want := e.dump(t)

	again := scenario()
	for i, got := range e.appendAll(t, again...) {
		// The snapshot is recognised by its content before its key.
		wantOutcome := store.OutcomeDuplicate
		if again[i].Key == "sync:1" {
			wantOutcome = store.OutcomeUnchanged
		}
		if got != wantOutcome {
			t.Errorf("AppendAndApply(%s) again = %s, want %s", again[i].Key, got, wantOutcome)
		}
	}
	diff(t, "after appending everything twice", e.dump(t), want)
	if got := e.count(t, `SELECT count(*) FROM events`); got != len(again) {
		t.Errorf("events recorded = %d, want %d", got, len(again))
	}
}

// A sync that reads what the last one read appends nothing, and one that
// reads a state seen before, with another in between, is applied.
func TestSnapshotDigest(t *testing.T) {
	e := newEnv(t)
	e.appendAll(t, setup()...)

	steps := []struct {
		key    string
		checks string
		want   store.Outcome
	}{
		{"run:1", "PENDING", store.OutcomeApplied},
		{"run:2", "PENDING", store.OutcomeUnchanged},
		{"run:3", "SUCCESS", store.OutcomeApplied},
		{"run:4", "PENDING", store.OutcomeApplied},
	}
	for i, step := range steps {
		// A check run moves neither the thread's updated_at nor its head.
		got := e.appendAll(t, event(step.key, 10+i, synced(publicRepoID, 7, 10, "head1", step.checks)))
		if got[0] != step.want {
			t.Errorf("AppendAndApply(%s, checks %s) = %s, want %s", step.key, step.checks, got[0], step.want)
		}
	}

	var checks string
	if err := e.super.QueryRow(t.Context(),
		`SELECT checks_state FROM pulls WHERE repo_id = 101 AND number = 7`).Scan(&checks); err != nil {
		t.Fatalf("read checks_state: %v", err)
	}
	if checks != "PENDING" {
		t.Errorf("checks_state = %q, want PENDING", checks)
	}
}

// Events applied in the wrong order, and more than once, leave the rows
// that applying each once in order does.
func TestOutOfOrder(t *testing.T) {
	scenario := func() []store.Event {
		older := synced(publicRepoID, 7, 10, "head1", "PENDING")
		newer := synced(publicRepoID, 7, 20, "head2", "SUCCESS")
		newer.Labels = []store.Label{{Name: "ready", Color: "0e8a16"}}
		newer.ReviewRequests = nil
		newer.Files = []store.File{{Path: "c.go", Status: "added", Additions: 1}}

		hintOlder := &store.ThreadHinted{Thread: thread(publicRepoID, 8, 10, "h1")}
		hintNewer := &store.ThreadHinted{Thread: thread(publicRepoID, 8, 20, "h2")}
		hintNewer.State = store.StateClosed
		hintNewer.ClosedAt = atp(20)

		return []store.Event{
			event("sync:older", 10, older),
			event("sync:newer", 20, newer),
			event("hint:older", 10, hintOlder),
			event("hint:newer", 20, hintNewer),
			event("comment:v1", 12, comment(901, publicRepoID, 7, "first", 12)),
			event("comment:v2", 15, comment(901, publicRepoID, 7, "edited", 15)),
			// A dismissed review keeps the time it was submitted.
			event("review:submitted", 13, review(900, publicRepoID, 7, "APPROVED", 13)),
			event("review:dismissed", 14, review(900, publicRepoID, 7, store.ReviewDismissed, 13)),
			event("comment:other", 16, comment(902, publicRepoID, 7, "to be deleted", 16)),
			event("comment:other:deleted", 17, &store.EntryDeleted{
				EntryKind: store.EntryComment, ID: 902, RepoID: publicRepoID, Number: 7,
			}),
		}
	}

	inOrder := newEnv(t)
	inOrder.appendAll(t, setup()...)
	inOrder.appendAll(t, scenario()...)
	want := inOrder.dump(t)

	orders := map[string]func([]store.Event) []store.Event{
		"reversed": func(ev []store.Event) []store.Event {
			slices.Reverse(ev)
			return ev
		},
		"newer first, then everything again": func(ev []store.Event) []store.Event {
			out := []store.Event{ev[1], ev[3], ev[5], ev[7], ev[9]}
			return append(out, ev...)
		},
	}
	for name, order := range orders {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			e.appendAll(t, setup()...)
			e.appendAll(t, order(scenario())...)
			diff(t, name, e.dump(t), want)
		})
	}
}

// A hint that moves the head clears what was computed for the old one,
// and one that does not keeps it.
func TestHintedHeadChange(t *testing.T) {
	e := newEnv(t)
	e.appendAll(t, setup()...)
	e.appendAll(t, event("sync:1", 10, synced(publicRepoID, 7, 10, "head1", "SUCCESS")))

	read := func() (head, checks, decision, filesHead, digest string, files, labels int) {
		t.Helper()
		err := e.super.QueryRow(t.Context(), `
SELECT head_sha, checks_state, review_decision, files_head_sha, snapshot_digest,
       (SELECT count(*) FROM pull_files f WHERE f.repo_id = p.repo_id AND f.number = p.number),
       (SELECT count(*) FROM thread_labels l WHERE l.repo_id = p.repo_id AND l.number = p.number)
FROM pulls p WHERE repo_id = 101 AND number = 7`).Scan(&head, &checks, &decision, &filesHead, &digest, &files, &labels)
		if err != nil {
			t.Fatalf("read pull: %v", err)
		}
		return head, checks, decision, filesHead, digest, files, labels
	}

	edited := &store.ThreadHinted{
		Thread:   thread(publicRepoID, 7, 11, "head1"),
		Activity: []store.Activity{{Kind: "edited"}},
	}
	e.appendAll(t, event("hint:edited", 11, edited))
	head, checks, decision, filesHead, digest, files, labels := read()
	if head != "head1" || checks != "SUCCESS" || decision != "REVIEW_REQUIRED" || filesHead != "head1" || files != 2 || labels != 2 {
		t.Errorf("after an edit: head %q, checks %q, decision %q, files for %q (%d), %d labels; want everything kept",
			head, checks, decision, filesHead, files, labels)
	}
	if digest != "" {
		t.Errorf("after an edit: snapshot_digest = %q, want it cleared", digest)
	}

	noLabels := []store.Label{}
	pushed := &store.ThreadHinted{
		Thread:   thread(publicRepoID, 7, 12, "head2"),
		Labels:   &noLabels,
		Activity: []store.Activity{{Kind: "head_changed", Subject: "head2"}},
	}
	e.appendAll(t, event("hint:pushed", 12, pushed))
	head, checks, decision, filesHead, _, files, labels = read()
	if head != "head2" || checks != "" || decision != "" || filesHead != "" || files != 0 {
		t.Errorf("after a push: head %q, checks %q, decision %q, files for %q (%d); want head2 and the rest cleared",
			head, checks, decision, filesHead, files)
	}
	if labels != 0 {
		t.Errorf("after a push with an empty label set: %d labels, want 0", labels)
	}

	// The sync that read the first head again is older than the push.
	got := e.appendAll(t, event("sync:late", 13, synced(publicRepoID, 7, 10, "head1", "SUCCESS")))
	if got[0] != store.OutcomeStale {
		t.Errorf("AppendAndApply(a sync older than the hint) = %s, want %s", got[0], store.OutcomeStale)
	}
	if head, _, _, _, _, _, _ := read(); head != "head2" {
		t.Errorf("after a stale sync: head %q, want head2", head)
	}
	if n := e.count(t, `SELECT count(*) FROM timeline WHERE repo_id = 101 AND number = 7`); n != 2 {
		t.Errorf("timeline rows = %d, want 2", n)
	}
	if n := e.count(t, `SELECT count(*) FROM events WHERE outcome = 'stale'`); n != 1 {
		t.Errorf("events marked stale = %d, want 1", n)
	}
}

func TestAppendDelivery(t *testing.T) {
	e := newEnv(t)
	ctx := t.Context()
	e.appendAll(t, setup()...)

	delivery := func(guid string) *store.Delivery {
		return &store.Delivery{
			GUID: guid, Event: "issue_comment", Action: "created", App: "lore",
			InstallationID: installationID, RepoID: publicRepoID, ReceivedAt: at(30),
			Payload: []byte(`{"action":"created"}`),
		}
	}
	events := func(guid string) []store.Event {
		m := comment(901, publicRepoID, 7, "first", 30)
		ev := event(store.DeliveryKey(guid, m), 30, m)
		ev.Source = store.SourceWebhook
		return []store.Event{ev}
	}

	first, err := e.writer.AppendDelivery(ctx, delivery("guid-1"), events("guid-1")...)
	if err != nil {
		t.Fatalf("AppendDelivery() = %v", err)
	}
	if first.Duplicate || len(first.Outcomes) != 1 || first.Outcomes[0] != store.OutcomeApplied {
		t.Errorf("AppendDelivery() = %+v, want one applied event", first)
	}

	again, err := e.writer.AppendDelivery(ctx, delivery("guid-1"), events("guid-1")...)
	if err != nil {
		t.Fatalf("AppendDelivery() again = %v", err)
	}
	if !again.Duplicate {
		t.Errorf("AppendDelivery() again = %+v, want a duplicate", again)
	}

	if _, err := e.writer.AppendDelivery(ctx, delivery("guid-2")); err != nil {
		t.Fatalf("AppendDelivery() with no events = %v", err)
	}
	failed := delivery("guid-3")
	failed.Error = "unexpected payload"
	if _, err := e.writer.AppendDelivery(ctx, failed); err != nil {
		t.Fatalf("AppendDelivery() of a failed delivery = %v", err)
	}

	for query, want := range map[string]int{
		`SELECT count(*) FROM deliveries WHERE guid = 'guid-1' AND status = 'applied'`: 1,
		`SELECT count(*) FROM deliveries WHERE guid = 'guid-2' AND status = 'ignored'`: 1,
		`SELECT count(*) FROM deliveries WHERE guid = 'guid-3' AND status = 'failed'`:  1,
		`SELECT count(*) FROM events WHERE delivery_guid = 'guid-1'`:                   1,
		`SELECT count(*) FROM entries WHERE id = 901`:                                  1,
	} {
		if got := e.count(t, query); got != want {
			t.Errorf("%s = %d, want %d", query, got, want)
		}
	}
}

// everything is a log that exercises every mutation: what a rebuild has
// to reproduce.
func everything() []store.Event {
	renamed := &store.LabelUpserted{
		RepoID: publicRepoID, Label: store.Label{Name: "defect", Color: "d73a4a"}, PreviousName: "bug",
	}
	team := store.Team{ID: 501, OwnerID: org.ID, Slug: "platform", Name: "Platform"}
	pushed := &store.ThreadHinted{
		Thread:   thread(publicRepoID, 7, 25, "head3"),
		Activity: []store.Activity{{Kind: "head_changed", Subject: "head3"}, {Kind: "labeled", Subject: "defect"}},
	}
	stale := &store.ThreadHinted{
		Thread:   thread(publicRepoID, 7, 5, "head0"),
		Activity: []store.Activity{{Kind: "opened"}},
	}

	return append(setup(),
		event("sync:7:1", 10, synced(publicRepoID, 7, 10, "head1", "PENDING")),
		event("sync:7:2", 20, synced(publicRepoID, 7, 20, "head2", "SUCCESS")),
		event("hint:7:stale", 21, stale),
		event("hint:7:pushed", 25, pushed),
		event("sync:8", 12, synced(publicRepoID, 8, 12, "h1", "FAILURE")),
		event("sync:private", 12, synced(privateRepoID, 3, 12, "p1", "SUCCESS")),
		event("comment:v1", 12, comment(901, publicRepoID, 7, "first", 12)),
		event("comment:v2", 15, comment(901, publicRepoID, 7, "edited", 15)),
		event("comment:stale", 16, comment(901, publicRepoID, 7, "older", 13)),
		event("review:submitted", 13, review(900, publicRepoID, 7, "APPROVED", 13)),
		event("review:dismissed", 14, review(900, publicRepoID, 7, store.ReviewDismissed, 13)),
		event("comment:other", 16, comment(902, publicRepoID, 7, "to be deleted", 16)),
		event("comment:other:deleted", 17, &store.EntryDeleted{
			EntryKind: store.EntryComment, ID: 902, RepoID: publicRepoID, Number: 7,
		}),
		event("comment:other:late", 18, comment(902, publicRepoID, 7, "back again", 19)),
		event("label:renamed", 26, renamed),
		event("label:deleted", 27, &store.LabelDeleted{RepoID: publicRepoID, Name: "area/api"}),
		event("team:upserted", 28, &store.TeamUpserted{Team: team}),
		event("team:members", 29, &store.TeamMembersSet{Team: team, Members: []store.User{alice, bob}}),
		event("team:left", 30, &store.TeamMemberChanged{Team: team, Member: alice, Removed: true}),
		event("team:joined", 31, &store.TeamMemberChanged{Team: team, Member: bot}),
		event("team:members:again", 32, &store.TeamMembersSet{Team: team, Members: []store.User{bob, bot}}),
		event("team:gone", 33, &store.TeamUpserted{Team: store.Team{ID: 502, OwnerID: org.ID, Slug: "old"}}),
		event("team:gone:deleted", 34, &store.TeamDeleted{ID: 502}),
		event("noted", 35, &store.Noted{
			Event: "issues", Action: "opened", RepoID: publicRepoID, Number: 40,
			Payload: []byte(`{"action":"opened"}`),
		}),
		event("repo:third", 36, &store.RepoUpserted{Repo: repo(103, "old", false, true)}),
		event("sync:third", 37, synced(103, 1, 37, "t1", "SUCCESS")),
		event("comment:third", 38, comment(950, 103, 1, "soon gone", 38)),
		event("repo:third:removed", 39, &store.RepoRemoved{ID: 103}),
		event("repo:third:purged", 40, &store.RepoPurged{ID: 103}),
		event("repo:private:out", 41, &store.RepoUpserted{Repo: repo(privateRepoID, "secrets", true, false)}),
	)
}

// Replaying the log produces the projections that applying each event
// as it arrived did.
func TestRebuild(t *testing.T) {
	e := newEnv(t)
	ctx := t.Context()

	events := everything()
	e.appendAll(t, events...)
	want := e.dump(t)

	// A person who signed in and appears in no event survives a rebuild.
	if _, err := e.api.Exec(ctx,
		`INSERT INTO users (id, login, updated_at) VALUES (99, 'carol', now())`); err != nil {
		t.Fatalf("insert a signed-in user: %v", err)
	}
	want = e.dump(t)
	outbox := e.count(t, `SELECT count(*) FROM outbox`)

	res, err := e.writer.Rebuild(ctx)
	if err != nil {
		t.Fatalf("Rebuild() = %v", err)
	}
	// The purge trimmed the two events that built the purged threads.
	if wantEvents := int64(len(events) - 2); res.Events != wantEvents {
		t.Errorf("Rebuild() replayed %d events, want %d", res.Events, wantEvents)
	}
	diff(t, "after Rebuild", e.dump(t), want)
	if got := e.count(t, `SELECT count(*) FROM outbox`); got != outbox {
		t.Errorf("outbox rows after Rebuild = %d, want %d", got, outbox)
	}

	// Retention trims what later events replaced, and the rebuild still
	// agrees.
	if _, err := e.super.Exec(ctx, `UPDATE events SET recorded_at = recorded_at - interval '100 days'`); err != nil {
		t.Fatalf("age the events: %v", err)
	}
	trimmed, err := e.writer.TrimEvents(ctx, at(0).AddDate(1, 0, 0))
	if err != nil {
		t.Fatalf("TrimEvents() = %v", err)
	}
	// sync:7:1 (replaced by sync:7:2), comment:v1 (by v2), comment:stale,
	// review:submitted (by the dismissal), comment:other (by its
	// deletion), comment:other:late (stale) and team:members (by the
	// second listing).
	if trimmed != 7 {
		t.Errorf("TrimEvents() trimmed %d events, want 7", trimmed)
	}
	if _, err := e.writer.Rebuild(ctx); err != nil {
		t.Fatalf("Rebuild() after TrimEvents = %v", err)
	}
	diff(t, "after TrimEvents and Rebuild", e.dump(t), want)
}

func TestRepoPurged(t *testing.T) {
	e := newEnv(t)
	ctx := t.Context()
	e.appendAll(t, setup()...)
	e.appendAll(t,
		event("sync:private", 12, synced(privateRepoID, 3, 12, "p1", "SUCCESS")),
		event("comment:private", 13, comment(950, privateRepoID, 3, "secret", 13)),
	)
	if _, err := e.api.Exec(ctx, `
INSERT INTO review_drafts (user_id, repo_id, number, head_sha, body) VALUES (11, 102, 3, 'p1', 'draft');
`); err != nil {
		t.Fatalf("insert a draft: %v", err)
	}

	// A repository that is in scope is not purged.
	got := e.appendAll(t, event("purge:early", 14, &store.RepoPurged{ID: privateRepoID}))
	if got[0] != store.OutcomeStale {
		t.Errorf("AppendAndApply(purge of an in-scope repository) = %s, want %s", got[0], store.OutcomeStale)
	}
	if n := e.count(t, `SELECT count(*) FROM threads WHERE repo_id = 102`); n != 1 {
		t.Fatalf("threads after a refused purge = %d, want 1", n)
	}

	e.appendAll(t,
		event("repo:private:out", 15, &store.RepoUpserted{Repo: repo(privateRepoID, "secrets", true, false)}),
		event("purge", 16, &store.RepoPurged{ID: privateRepoID}),
	)
	for query, want := range map[string]int{
		`SELECT count(*) FROM threads WHERE repo_id = 102`:                                               0,
		`SELECT count(*) FROM pulls WHERE repo_id = 102`:                                                 0,
		`SELECT count(*) FROM pull_files WHERE repo_id = 102`:                                            0,
		`SELECT count(*) FROM entries WHERE repo_id = 102`:                                               0,
		`SELECT count(*) FROM review_drafts WHERE repo_id = 102`:                                         0,
		`SELECT count(*) FROM repos WHERE id = 102 AND purged_at IS NOT NULL`:                            1,
		`SELECT count(*) FROM events WHERE repo_id = 102 AND payload IS NULL`:                            2,
		`SELECT count(*) FROM events WHERE repo_id = 102 AND kind LIKE 'repo.%' AND payload IS NOT NULL`: 4,
	} {
		if got := e.count(t, query); got != want {
			t.Errorf("%s = %d, want %d", query, got, want)
		}
	}
}

func TestDeleteDeliveries(t *testing.T) {
	e := newEnv(t)
	ctx := t.Context()

	for guid, received := range map[string]int{"old": 0, "new": 60 * 24 * 10} {
		if _, err := e.writer.AppendDelivery(ctx, &store.Delivery{
			GUID: guid, Event: "ping", ReceivedAt: at(received),
		}); err != nil {
			t.Fatalf("AppendDelivery(%s) = %v", guid, err)
		}
	}

	n, err := e.writer.DeleteDeliveries(ctx, at(60*24))
	if err != nil {
		t.Fatalf("DeleteDeliveries() = %v", err)
	}
	if n != 1 {
		t.Errorf("DeleteDeliveries() removed %d, want 1", n)
	}
	if got := e.count(t, `SELECT count(*) FROM deliveries WHERE guid = 'new'`); got != 1 {
		t.Errorf("the newer delivery was removed")
	}
}

// A read sees a thread only through a set that holds its repository.
func TestRepoSet(t *testing.T) {
	e := newEnv(t)
	ctx := t.Context()
	e.appendAll(t, setup()...)
	e.appendAll(t,
		event("sync:public", 10, synced(publicRepoID, 7, 10, "head1", "SUCCESS")),
		event("sync:private", 12, synced(privateRepoID, 3, 12, "p1", "SUCCESS")),
		event("comment:private", 13, comment(950, privateRepoID, 3, "secret", 13)),
	)
	// GitHub listed the private repository for alice, and for bob without
	// read access.
	if _, err := e.api.Exec(ctx, `
INSERT INTO user_repo_access (user_id, repo_id, can_pull) VALUES (11, 102, true), (12, 102, false);
INSERT INTO user_access (user_id, refreshed_at) VALUES (11, now()), (12, now())`); err != nil {
		t.Fatalf("insert access: %v", err)
	}

	sets := make(map[string]store.RepoSet)
	for name, id := range map[string]int64{"alice": alice.ID, "bob": bob.ID} {
		set, err := e.reader.RepoSet(ctx, id, time.Now().Add(-time.Hour))
		if err != nil {
			t.Fatalf("RepoSet(%s) = %v", name, err)
		}
		sets[name] = set
	}
	sets["nobody"] = store.RepoSet{}

	tests := []struct {
		who         string
		wantLen     int
		wantPublic  bool
		wantPrivate bool
	}{
		{"alice", 2, true, true},
		{"bob", 1, true, false},
		{"nobody", 0, false, false},
	}
	for _, tt := range tests {
		t.Run(tt.who, func(t *testing.T) {
			set := sets[tt.who]
			if set.Len() != tt.wantLen || set.Contains(publicRepoID) != tt.wantPublic || set.Contains(privateRepoID) != tt.wantPrivate {
				t.Errorf("RepoSet(%s) = %d repositories (public %t, private %t), want %d (public %t, private %t)",
					tt.who, set.Len(), set.Contains(publicRepoID), set.Contains(privateRepoID),
					tt.wantLen, tt.wantPublic, tt.wantPrivate)
			}

			_, err := e.reader.Thread(ctx, set, publicRepoID, 7)
			if got := err == nil; got != tt.wantPublic {
				t.Errorf("Thread(public) as %s = %v, want visible %t", tt.who, err, tt.wantPublic)
			}
			_, err = e.reader.Thread(ctx, set, privateRepoID, 3)
			if got := err == nil; got != tt.wantPrivate {
				t.Errorf("Thread(private) as %s = %v, want visible %t", tt.who, err, tt.wantPrivate)
			}
			if err != nil && !errors.Is(err, store.ErrNotFound) {
				t.Errorf("Thread(private) as %s = %v, want ErrNotFound", tt.who, err)
			}

			threads, err := e.reader.Threads(ctx, set, 50)
			if err != nil {
				t.Fatalf("Threads() = %v", err)
			}
			if len(threads) != tt.wantLen {
				t.Errorf("Threads() as %s returned %d, want %d", tt.who, len(threads), tt.wantLen)
			}

			entries, err := e.reader.Entries(ctx, set, privateRepoID, 3)
			if err != nil {
				t.Fatalf("Entries() = %v", err)
			}
			if got := len(entries) == 1; got != tt.wantPrivate {
				t.Errorf("Entries(private) as %s returned %d, want visible %t", tt.who, len(entries), tt.wantPrivate)
			}
		})
	}

	// A repository that leaves scope is in nobody's set.
	e.appendAll(t, event("repo:public:out", 20, &store.RepoUpserted{Repo: repo(publicRepoID, "widgets", false, false)}))
	set, err := e.reader.RepoSet(ctx, alice.ID, time.Now().Add(-time.Hour))
	if err != nil {
		t.Fatalf("RepoSet() = %v", err)
	}
	if set.Contains(publicRepoID) {
		t.Error("RepoSet() holds a repository that left scope")
	}
}

// The api role reads the projections and cannot write them, the log or
// the outbox.
func TestAPIRoleCannotWriteProjections(t *testing.T) {
	e := newEnv(t)
	ctx := t.Context()
	e.appendAll(t, setup()...)
	e.appendAll(t, event("sync:public", 10, synced(publicRepoID, 7, 10, "head1", "SUCCESS")))

	denied := []string{
		`UPDATE threads SET title = 'x'`,
		`DELETE FROM threads`,
		`INSERT INTO threads (repo_id, number, state, created_at, updated_at, observed_at) VALUES (101, 9, 'open', now(), now(), now())`,
		`UPDATE pulls SET head_sha = 'x'`,
		`DELETE FROM pull_files`,
		`DELETE FROM entries`,
		`UPDATE repos SET in_scope = true`,
		`DELETE FROM installations`,
		`DELETE FROM labels`,
		`DELETE FROM thread_labels`,
		`DELETE FROM review_requests`,
		`DELETE FROM assignees`,
		`DELETE FROM timeline`,
		`DELETE FROM teams`,
		`DELETE FROM team_members`,
		`DELETE FROM owners`,
		`DELETE FROM users`,
		`INSERT INTO events (key, source, kind, observed_at) VALUES ('k', 'action', 'x', now())`,
		`UPDATE events SET payload = NULL`,
		`DELETE FROM events`,
		`INSERT INTO outbox (kind, dedupe_key, payload) VALUES ('k', 'k', '{}')`,
		`DELETE FROM deliveries`,
		`UPDATE store_meta SET schema_version = 0`,
	}
	for _, stmt := range denied {
		_, err := e.api.Exec(ctx, stmt)
		var pgErr *pgconn.PgError
		if !errors.As(err, &pgErr) || pgErr.Code != "42501" {
			t.Errorf("as lore_api, %q = %v, want permission denied (42501)", stmt, err)
		}
	}

	allowed := []string{
		`INSERT INTO review_drafts (user_id, repo_id, number, head_sha, body) VALUES (11, 101, 7, 'head1', 'draft')`,
		`INSERT INTO viewed_files (user_id, repo_id, number, head_sha, path) VALUES (11, 101, 7, 'head1', 'a.go')`,
		`INSERT INTO user_repo_access (user_id, repo_id, can_pull) VALUES (11, 101, true)`,
		`INSERT INTO audit_log (user_id, login, action) VALUES (11, 'alice', 'review.submit')`,
		`UPDATE audit_log SET outcome = 'done', completed_at = now()`,
		`INSERT INTO users (id, login, updated_at) VALUES (99, 'carol', now())`,
	}
	for _, stmt := range allowed {
		if _, err := e.api.Exec(ctx, stmt); err != nil {
			t.Errorf("as lore_api, %q = %v, want it allowed", stmt, err)
		}
	}

	// The audit log is append-only to the role that writes it.
	_, err := e.api.Exec(ctx, `DELETE FROM audit_log`)
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "42501" {
		t.Errorf("as lore_api, DELETE FROM audit_log = %v, want permission denied (42501)", err)
	}
}

// An action is in the log before it is attempted, and completed once.
func TestAudit(t *testing.T) {
	e := newEnv(t)
	ctx := t.Context()
	audit := store.NewAudit(e.api)
	now := time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)

	id, err := audit.Begin(ctx, &store.Intent{
		UserID: 11, Login: "alice", Action: "review.approve", RepoID: 101, Number: 7,
		CommitSHA: "head1", RequestID: "req-1", Detail: map[string]any{"comments": 2},
	}, now)
	if err != nil {
		t.Fatalf("Begin() error = %v", err)
	}
	unseen, err := audit.Begin(ctx, &store.Intent{UserID: 11, Login: "alice", Action: "comment"}, now)
	if err != nil {
		t.Fatalf("Begin() with no thread error = %v", err)
	}

	got, err := audit.OfUser(ctx, 11, 10)
	if err != nil || len(got) != 2 {
		t.Fatalf("OfUser() = %+v, %v, want two rows", got, err)
	}
	if first := got[1]; first.ID != id || first.Outcome != store.AuditIntent || first.CompletedAt != nil ||
		first.Surface != store.SurfaceUI || first.RepoID != 101 || first.Number != 7 || first.CommitSHA != "head1" {
		t.Errorf("the intent = %+v, want an open row for 101/7 at head1 from the ui", first)
	}
	if got[0].ID != unseen || got[0].RepoID != 0 || got[0].Number != 0 {
		t.Errorf("the intent with no thread = %+v, want no repository and no number", got[0])
	}

	res := &store.AuditResult{Outcome: store.AuditRefused, GitHubStatus: 403, Error: "no", Detail: map[string]any{"review_id": 5}}
	if err := audit.Complete(ctx, id, res, now.Add(time.Second)); err != nil {
		t.Fatalf("Complete() error = %v", err)
	}
	if err := audit.Complete(ctx, id, &store.AuditResult{Outcome: store.AuditDone}, now); !errors.Is(err, store.ErrAuditClosed) {
		t.Errorf("Complete() twice error = %v, want ErrAuditClosed", err)
	}
	got, err = audit.OfUser(ctx, 11, 1)
	if err != nil {
		t.Fatalf("OfUser() error = %v", err)
	}
	if len(got) != 1 || got[0].ID != unseen {
		t.Fatalf("OfUser(limit 1) = %+v, want the newest row only", got)
	}
	got, _ = audit.OfUser(ctx, 11, 10)
	done := got[1]
	if done.Outcome != store.AuditRefused || done.GitHubStatus != 403 || done.Error != "no" || done.CompletedAt == nil ||
		done.Detail["comments"] != float64(2) || done.Detail["review_id"] != float64(5) {
		t.Errorf("the completed row = %+v, want it refused with 403 and both details", done)
	}
}

// With comment bodies off, what people wrote reaches neither the
// projections nor the log.
func TestMetadataOnly(t *testing.T) {
	e := newEnv(t)
	ctx := t.Context()
	e.appendAll(t, setup()...)

	pool, err := store.Open(ctx, e.db.WriterDSN())
	if err != nil {
		t.Fatalf("Open() = %v", err)
	}
	t.Cleanup(pool.Close)
	writer := store.NewWriter(pool, store.WithMetadataOnly())

	reviewComment := comment(903, publicRepoID, 7, "hunter2", 12)
	reviewComment.Entry.Kind = store.EntryReviewComment
	reviewComment.Entry.DiffHunk = "@@ -1 +1 @@\n-hunter2"
	hint := &store.ThreadHinted{Thread: thread(publicRepoID, 8, 11, "h1")}
	hint.Body = "hunter2"

	if _, err := writer.AppendDelivery(ctx,
		&store.Delivery{GUID: "guid-1", Event: "pull_request", ReceivedAt: at(10), Payload: []byte(`{"body":"hunter2"}`)},
		event("sync:1", 10, synced(publicRepoID, 7, 10, "head1", "SUCCESS")),
		event("hint:1", 11, hint),
		event("comment:1", 12, reviewComment),
		event("noted:1", 13, &store.Noted{Event: "issues", Payload: []byte(`{"body":"hunter2"}`)}),
	); err != nil {
		t.Fatalf("AppendDelivery() = %v", err)
	}

	for query, want := range map[string]int{
		`SELECT count(*) FROM threads WHERE body <> ''`:                                    0,
		`SELECT count(*) FROM threads WHERE title <> ''`:                                   2,
		`SELECT count(*) FROM entries WHERE body <> '' OR diff_hunk <> ''`:                 0,
		`SELECT count(*) FROM entries WHERE path = '' AND kind = 'review_comment'`:         1,
		`SELECT count(*) FROM deliveries WHERE payload IS NOT NULL`:                        0,
		`SELECT count(*) FROM events WHERE payload::text LIKE '%hunter2%'`:                 0,
		`SELECT count(*) FROM events WHERE payload::text LIKE '%why%'`:                     0,
		`SELECT count(*) FROM events WHERE kind = 'thread.synced' AND payload IS NOT NULL`: 1,
	} {
		if got := e.count(t, query); got != want {
			t.Errorf("%s = %d, want %d", query, got, want)
		}
	}
}
