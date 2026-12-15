//go:build integration

package store_test

import (
	"errors"
	"testing"
	"time"

	"github.com/donaldgifford/lore/internal/store"
)

// issue is issue number in repoID as it was at updated minutes.
func issue(repoID int64, number, updated int) *store.ThreadSynced {
	return &store.ThreadSynced{
		Thread: store.Thread{
			RepoID: repoID, Number: number, ThreadKind: store.ThreadIssue,
			NodeID: "I_1", Title: "It breaks", Body: "steps", State: store.StateOpen, Author: &alice,
			CreatedAt: at(1), UpdatedAt: at(updated),
		},
		CommentsCount: 1,
		Labels:        []store.Label{{Name: "bug", Color: "d73a4a"}},
		Assignees:     []store.User{bob},
	}
}

func TestIssueIsAThreadWithoutAPull(t *testing.T) {
	e := newEnv(t)
	events := append(setup(),
		event("issue:1", 10, issue(publicRepoID, 8, 10)),
		// Recorded before threads had a kind: a pull request.
		event("pull:1", 10, synced(publicRepoID, 7, 10, "head1", "SUCCESS")),
		event("issue:hint", 11, &store.ThreadHinted{Thread: func() store.Thread {
			th := issue(publicRepoID, 8, 11).Thread
			th.State, th.ClosedAt = store.StateClosed, atp(11)
			return th
		}()}),
	)
	for i, got := range e.appendAll(t, events...) {
		if got != store.OutcomeApplied {
			t.Errorf("AppendAndApply(%s) = %s, want %s", events[i].Key, got, store.OutcomeApplied)
		}
	}
	for query, want := range map[string]int{
		`SELECT count(*) FROM threads WHERE number = 8 AND kind = 'issue' AND state = 'closed' AND comments_count = 1`: 1,
		`SELECT count(*) FROM threads WHERE number = 7 AND kind = 'pull'`:                                              1,
		`SELECT count(*) FROM pulls WHERE number = 8`:                                                                  0,
		`SELECT count(*) FROM thread_labels WHERE number = 8`:                                                          1,
		`SELECT count(*) FROM assignees WHERE number = 8`:                                                              1,
		`SELECT count(*) FROM review_requests WHERE number = 8`:                                                        0,
	} {
		if got := e.count(t, query); got != want {
			t.Errorf("%s = %d, want %d", query, got, want)
		}
	}
}

func TestThreadRemoved(t *testing.T) {
	e := newEnv(t)
	events := append(setup(),
		event("issue:1", 10, issue(publicRepoID, 8, 10)),
		event("comment:1", 11, comment(901, publicRepoID, 8, "seen", 11)),
		event("removed:1", 12, &store.ThreadRemoved{RepoID: publicRepoID, Number: 8, Reason: "deleted"}),
	)
	got := e.appendAll(t, events...)
	if last := got[len(got)-1]; last != store.OutcomeApplied {
		t.Errorf("ThreadRemoved = %s, want applied", last)
	}
	for query, want := range map[string]int{
		`SELECT count(*) FROM threads WHERE number = 8`:       0,
		`SELECT count(*) FROM thread_labels WHERE number = 8`: 0,
		`SELECT count(*) FROM assignees WHERE number = 8`:     0,
		`SELECT count(*) FROM entries WHERE number = 8`:       0,
	} {
		if got := e.count(t, query); got != want {
			t.Errorf("%s = %d, want %d", query, got, want)
		}
	}
	// A hint that arrives after the removal does not bring it back.
	late := e.appendAll(t, event("issue:late", 14, &store.ThreadHinted{Thread: issue(publicRepoID, 8, 20).Thread}))
	if late[0] == store.OutcomeApplied || e.count(t, `SELECT count(*) FROM threads WHERE number = 8`) != 0 {
		t.Errorf("a hint after the removal = %s, want the thread to stay gone", late[0])
	}
	// Removing what is not there changes nothing.
	again := e.appendAll(t, event("removed:2", 13, &store.ThreadRemoved{RepoID: publicRepoID, Number: 8, Reason: "deleted"}))
	if again[0] == store.OutcomeApplied {
		t.Errorf("a second ThreadRemoved = %s, want it left alone", again[0])
	}
}

// TestNoIssueInPullViews: the inbox, the thread listing and the review
// screen read pull requests only. An issue that would match every view,
// opened by bob and assigned to him, appears in none of them.
func TestNoIssueInPullViews(t *testing.T) {
	e := newEnv(t)
	ctx := t.Context()
	opened := issue(publicRepoID, 8, 10)
	opened.Author = &bob
	e.appendAll(t, append(setup(), event("issue:1", 10, opened))...)
	if _, err := e.api.Exec(ctx, `
INSERT INTO user_repo_access (user_id, repo_id, can_pull) VALUES (12, 102, true);
INSERT INTO user_access (user_id, refreshed_at) VALUES (12, now())`); err != nil {
		t.Fatalf("insert access: %v", err)
	}
	set, err := e.reader.RepoSet(ctx, bob.ID, time.Now().Add(-time.Hour))
	if err != nil {
		t.Fatal(err)
	}

	q := store.InboxQuery{UserID: bob.ID, Login: "Bob", DoneSince: at(-60)}
	for _, view := range store.InboxViews() {
		if got := e.pageThrough(t, set, view, q); len(got) != 0 {
			t.Errorf("InboxView(%s) = %d rows, want no issue", view, len(got))
		}
	}
	counts, err := e.reader.InboxCounts(ctx, set, &q)
	if err != nil {
		t.Fatal(err)
	}
	for view, n := range counts {
		if n != 0 {
			t.Errorf("InboxCounts()[%s] = %d, want 0", view, n)
		}
	}
	if threads, err := e.reader.Threads(ctx, set, 50); err != nil || len(threads) != 0 {
		t.Errorf("Threads() = %d, %v; want none", len(threads), err)
	}
	if _, err := e.reader.Thread(ctx, set, publicRepoID, 8); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("Thread(issue) = %v, want ErrNotFound", err)
	}
	if _, err := e.reader.PullByName(ctx, set, "acme", "widgets", 8); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("PullByName(issue) = %v, want ErrNotFound", err)
	}
}
