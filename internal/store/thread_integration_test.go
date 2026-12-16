//go:build integration

package store_test

import (
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/donaldgifford/lore/internal/store"
)

// TestThreadPageReads: the thread page reads an issue as well as a pull
// request, leaves out a deleted comment and a pending review, and finds
// nothing outside the caller's repositories.
func TestThreadPageReads(t *testing.T) {
	e := newEnv(t)
	ctx := t.Context()
	e.appendAll(t, append(setup(),
		event("issue:1", 10, issue(publicRepoID, 8, 10)),
		event("comment:1", 11, comment(901, publicRepoID, 8, "first", 11)),
		event("comment:2", 12, comment(902, publicRepoID, 8, "gone", 12)),
		event("comment:2:deleted", 13, &store.EntryDeleted{EntryKind: store.EntryComment, ID: 902, RepoID: publicRepoID, Number: 8}),
		event("pull:1", 10, synced(publicRepoID, 7, 10, "head1", "SUCCESS")),
		event("review:1", 14, review(951, publicRepoID, 7, "APPROVED", 14)),
		event("review:2", 15, review(952, publicRepoID, 7, "PENDING", 15)),
		event("hint:closed", 16, &store.ThreadHinted{Thread: func() store.Thread {
			th := issue(publicRepoID, 8, 16).Thread
			th.State, th.ClosedAt = store.StateClosed, atp(16)
			return th
		}(), Activity: []store.Activity{{Kind: "closed"}}}),
	)...)
	if _, err := e.api.Exec(ctx, `
INSERT INTO user_repo_access (user_id, repo_id, can_pull) VALUES (12, 102, true);
INSERT INTO user_access (user_id, refreshed_at) VALUES (12, now())`); err != nil {
		t.Fatalf("insert access: %v", err)
	}
	set, err := e.reader.RepoSet(ctx, bob.ID, time.Now().Add(-time.Hour))
	if err != nil {
		t.Fatal(err)
	}

	h, err := e.reader.ThreadByName(ctx, set, "ACME", "Widgets", 8)
	if err != nil {
		t.Fatalf("ThreadByName(issue) = %v", err)
	}
	if h.Kind != store.ThreadIssue || h.State != store.StateClosed || h.Draft != nil || h.ClosedAt == nil ||
		len(h.Labels) != 1 || len(h.Assignees) != 1 || h.Assignees[0].Login != "bob" {
		t.Errorf("ThreadByName(issue) = %+v, want a closed issue with its label and bob assigned", h)
	}
	written, timeline, err := e.reader.Conversation(ctx, set, publicRepoID, 8)
	if err != nil {
		t.Fatal(err)
	}
	if len(written) != 1 || written[0].ID != 901 {
		t.Errorf("Conversation(issue) entries = %+v, want only comment 901: 902 was deleted", written)
	}
	if !slices.ContainsFunc(timeline, func(i store.TimelineItem) bool { return i.Kind == "closed" }) {
		t.Errorf("Conversation(issue) timeline = %+v, want the close", timeline)
	}

	p, err := e.reader.ThreadByName(ctx, set, "acme", "widgets", 7)
	if err != nil || p.Kind != store.ThreadPull || p.Draft == nil {
		t.Fatalf("ThreadByName(pull) = %+v, %v; want a pull request with its draft flag", p, err)
	}
	written, _, err = e.reader.Conversation(ctx, set, publicRepoID, 7)
	if err != nil || len(written) != 1 || written[0].ID != 951 || written[0].State != "APPROVED" {
		t.Errorf("Conversation(pull) = %+v, %v; want only the approval, not the pending review", written, err)
	}

	// Outside the set: as if it did not exist.
	if _, err := e.reader.ThreadByName(ctx, store.RepoSet{}, "acme", "widgets", 8); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("ThreadByName(outside) = %v, want ErrNotFound", err)
	}
	if w, tl, err := e.reader.Conversation(ctx, store.RepoSet{}, publicRepoID, 8); err != nil || len(w) != 0 || len(tl) != 0 {
		t.Errorf("Conversation(outside) = %d entries, %d events, %v; want nothing", len(w), len(tl), err)
	}
}
