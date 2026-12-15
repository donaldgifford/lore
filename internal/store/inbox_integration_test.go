//go:build integration

package store_test

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/donaldgifford/lore/internal/store"
)

const platformTeamID = 501

// inboxPull is an open pull request of alice's that is in nobody's
// inbox until change says otherwise.
func inboxPull(repoID int64, number, updated int, change func(*store.ThreadSynced)) store.Event {
	m := &store.ThreadSynced{
		Thread:    thread(repoID, number, updated, "head1"),
		Mergeable: "MERGEABLE", ReviewDecision: "REVIEW_REQUIRED", ChecksState: "SUCCESS",
		Labels: []store.Label{{Name: "bug", Color: "d73a4a"}},
	}
	if change != nil {
		change(m)
	}
	return event(fmt.Sprintf("inbox:%d:%d", repoID, number), updated, m)
}

// bobReviewed is a review of bob's on commit sha, left at minute.
func bobReviewed(id int64, repoID int64, number int, state, sha string, minute int) store.Event {
	return event(fmt.Sprintf("inbox:review:%d", id), minute, &store.EntryUpserted{Entry: store.Entry{
		Kind: store.EntryReview, ID: id, RepoID: repoID, Number: number, Author: &bob,
		State: state, CommitSHA: sha, CreatedAt: at(minute), UpdatedAt: at(minute),
	}})
}

var (
	askBob  = store.ReviewRequest{Kind: store.ReviewerUser, ID: bob.ID, Name: bob.Login}
	askTeam = store.ReviewRequest{Kind: store.ReviewerTeam, ID: platformTeamID, Name: "platform"}
)

func ask(who ...store.ReviewRequest) func(*store.ThreadSynced) {
	return func(m *store.ThreadSynced) { m.ReviewRequests = who }
}

func bobs(change func(*store.ThreadSynced)) func(*store.ThreadSynced) {
	return func(m *store.ThreadSynced) {
		m.Author = &bob
		if change != nil {
			change(m)
		}
	}
}

// inboxFixture is one pull request for every way into and out of bob's
// inbox. The comment on each says where it belongs.
func inboxFixture() []store.Event {
	team := store.Team{ID: platformTeamID, OwnerID: org.ID, Slug: "platform", Name: "Platform"}
	asked := []store.Activity{{Kind: "review_requested", Subject: bob.Login}}
	long := at(-60 * 24 * 30)
	return []store.Event{
		event("inbox:team", 1, &store.TeamMembersSet{Team: team, Members: []store.User{bob}}),

		// needs-review: asked directly, and the webhook said when.
		event("inbox:hint:1", 10, &store.ThreadHinted{Thread: thread(publicRepoID, 1, 10, "head1"), Activity: asked}),
		inboxPull(publicRepoID, 1, 20, ask(askBob)),
		// needs-review: asked through a team bob is in.
		inboxPull(publicRepoID, 2, 21, ask(askTeam)),
		// nowhere: asked, but bob already reviewed this head.
		inboxPull(publicRepoID, 3, 22, ask(askBob)),
		bobReviewed(903, publicRepoID, 3, "COMMENTED", "head1", 15),
		// changed-since: bob approved an older head.
		inboxPull(publicRepoID, 4, 23, nil),
		bobReviewed(904, publicRepoID, 4, "APPROVED", "head0", 5),
		// needs-review only: reviewed an older head and asked again.
		inboxPull(publicRepoID, 5, 24, ask(askBob)),
		bobReviewed(905, publicRepoID, 5, "APPROVED", "head0", 5),
		// mine-attention, twice over.
		inboxPull(publicRepoID, 6, 25, bobs(func(m *store.ThreadSynced) { m.ReviewDecision = "CHANGES_REQUESTED" })),
		inboxPull(publicRepoID, 7, 26, bobs(func(m *store.ThreadSynced) { m.ReviewDecision, m.ChecksState = "APPROVED", "FAILURE" })),
		// mine-ready.
		inboxPull(publicRepoID, 8, 27, bobs(func(m *store.ThreadSynced) { m.ReviewDecision = "APPROVED" })),
		// mine-waiting, on a person and a team.
		inboxPull(publicRepoID, 9, 28, bobs(ask(store.ReviewRequest{Kind: store.ReviewerUser, ID: alice.ID, Name: alice.Login}, askTeam))),
		// mine-drafts.
		inboxPull(publicRepoID, 10, 29, bobs(func(m *store.ThreadSynced) { m.Draft = true })),
		// done: merged by bob.
		inboxPull(publicRepoID, 11, 30, func(m *store.ThreadSynced) {
			m.State, m.MergedAt, m.ClosedAt, m.MergedBy = store.StateMerged, atp(30), atp(30), &bob
		}),
		// done: bob closed his own.
		inboxPull(publicRepoID, 12, 31, bobs(func(m *store.ThreadSynced) { m.State, m.ClosedAt = store.StateClosed, atp(31) })),
		// done: bob approved the head it still has.
		inboxPull(publicRepoID, 13, 32, nil),
		bobReviewed(913, publicRepoID, 13, "APPROVED", "head1", 31),
		// nowhere: merged by bob too long ago.
		inboxPull(publicRepoID, 14, -60*24*30, func(m *store.ThreadSynced) {
			m.State, m.MergedAt, m.ClosedAt, m.MergedBy = store.StateMerged, &long, &long, &bob
		}),
		// nowhere: asked of bob, but a draft.
		inboxPull(publicRepoID, 15, 33, func(m *store.ThreadSynced) { m.Draft, m.ReviewRequests = true, []store.ReviewRequest{askBob} }),
		// needs-review, in the private repository.
		inboxPull(privateRepoID, 1, 34, ask(askBob)),
		// needs-review, opened by bots: one GitHub says is a bot, and one
		// known only by its login.
		inboxPull(publicRepoID, 16, 35, by(store.User{ID: 901, Login: "renovate-app", Type: "Bot"}, askBob)),
		inboxPull(publicRepoID, 17, 36, by(store.User{ID: 902, Login: "dependabot[bot]"}, askBob)),
	}
}

func by(author store.User, who ...store.ReviewRequest) func(*store.ThreadSynced) {
	return func(m *store.ThreadSynced) { m.Author, m.ReviewRequests = &author, who }
}

// botOpened is the fixture's pull requests that a bot opened.
func botOpened(k pullKey) bool { return k.repo == publicRepoID && (k.number == 16 || k.number == 17) }

type pullKey struct {
	repo   int64
	number int
}

// pageThrough reads a whole view two rows at a time.
func (e *env) pageThrough(t *testing.T, set store.RepoSet, view store.InboxView, q store.InboxQuery) []store.InboxRecord {
	t.Helper()
	const size = 2
	var out []store.InboxRecord
	q.Limit = size
	for range 20 {
		page, err := e.reader.InboxView(t.Context(), set, view, &q)
		if err != nil {
			t.Fatalf("InboxView(%s) = %v", view, err)
		}
		out = append(out, page...)
		if len(page) < size {
			return out
		}
		last := page[len(page)-1]
		q.After = &store.InboxCursor{UpdatedAt: last.UpdatedAt, RepoID: last.RepoID, Number: last.Number}
	}
	t.Fatalf("InboxView(%s) never ran out", view)
	return nil
}

func TestInbox(t *testing.T) {
	e := newEnv(t)
	ctx := t.Context()
	e.appendAll(t, setup()...)
	e.appendAll(t, inboxFixture()...)
	if _, err := e.api.Exec(ctx, `
INSERT INTO user_repo_access (user_id, repo_id, can_pull) VALUES (12, 102, true);
INSERT INTO user_access (user_id, refreshed_at) VALUES (12, now())`); err != nil {
		t.Fatalf("insert access: %v", err)
	}
	everything, err := e.reader.RepoSet(ctx, bob.ID, time.Now().Add(-time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	// A listing too old to trust: the public repository only.
	publicOnly, err := e.reader.RepoSet(ctx, bob.ID, time.Now().Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if everything.Len() != 2 || publicOnly.Len() != 1 {
		t.Fatalf("sets hold %d and %d repositories, want 2 and 1", everything.Len(), publicOnly.Len())
	}
	query := store.InboxQuery{UserID: bob.ID, Login: "Bob", DoneSince: at(-60)}

	pub := func(numbers ...int) []pullKey {
		out := make([]pullKey, 0, len(numbers))
		for _, n := range numbers {
			out = append(out, pullKey{publicRepoID, n})
		}
		return out
	}
	// Newest activity first.
	want := map[store.InboxView][]pullKey{
		store.ViewNeedsReview:   slices.Concat(pub(17, 16), []pullKey{{privateRepoID, 1}}, pub(5, 2, 1)),
		store.ViewChangedSince:  pub(4),
		store.ViewMineAttention: pub(7, 6),
		store.ViewMineWaiting:   pub(9),
		store.ViewMineReady:     pub(8),
		store.ViewMineDrafts:    pub(10),
		store.ViewDone:          pub(13, 12, 11),
	}

	tests := []struct {
		name   string
		set    store.RepoSet
		narrow func(*store.InboxQuery)
		// keep says which of the expected rows this case still sees.
		keep func(pullKey) bool
	}{
		{name: "everything bob may see", set: everything, keep: func(pullKey) bool { return true }},
		{name: "without the private repository", set: publicOnly, keep: func(k pullKey) bool { return k.repo == publicRepoID }},
		{name: "nothing visible", set: store.RepoSet{}, keep: func(pullKey) bool { return false }},
		{
			name: "narrowed to the owner", set: everything, keep: func(pullKey) bool { return true },
			narrow: func(q *store.InboxQuery) { q.Owner = "ACME" },
		},
		{
			name: "narrowed to one repository", set: everything, keep: func(k pullKey) bool { return k.repo == privateRepoID },
			narrow: func(q *store.InboxQuery) { q.Owner, q.Repo = "acme", "secrets" },
		},
		{
			// The same answer as a repository that does not exist.
			name: "narrowed to a repository outside the set", set: publicOnly, keep: func(pullKey) bool { return false },
			narrow: func(q *store.InboxQuery) { q.Owner, q.Repo = "acme", "secrets" },
		},
		{
			name: "narrowed to a repository that does not exist", set: everything, keep: func(pullKey) bool { return false },
			narrow: func(q *store.InboxQuery) { q.Repo = "nope" },
		},
		{
			name: "narrowed to people", set: everything, keep: func(k pullKey) bool { return !botOpened(k) },
			narrow: func(q *store.InboxQuery) { q.Author = store.AuthorPeople },
		},
		{
			name: "narrowed to bots", set: everything, keep: botOpened,
			narrow: func(q *store.InboxQuery) { q.Author = store.AuthorBots },
		},
		{
			name: "narrowed to bots in a repository with none", set: everything, keep: func(pullKey) bool { return false },
			narrow: func(q *store.InboxQuery) { q.Owner, q.Repo, q.Author = "acme", "secrets", store.AuthorBots },
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			q := query
			if tt.narrow != nil {
				tt.narrow(&q)
			}
			counts, err := e.reader.InboxCounts(ctx, tt.set, &q)
			if err != nil {
				t.Fatalf("InboxCounts() = %v", err)
			}
			for _, view := range store.InboxViews() {
				var wantKeys []pullKey
				for _, k := range want[view] {
					if tt.keep(k) {
						wantKeys = append(wantKeys, k)
					}
				}
				var got []pullKey
				for _, r := range e.pageThrough(t, tt.set, view, q) {
					got = append(got, pullKey{r.RepoID, r.Number})
				}
				if !slices.Equal(got, wantKeys) {
					t.Errorf("%s = %v, want %v", view, got, wantKeys)
				}
				// The count is the view's own rows, never more.
				if counts[view] != len(got) {
					t.Errorf("InboxCounts()[%s] = %d, but the view pages through %d", view, counts[view], len(got))
				}
			}
		})
	}

	t.Run("the repositories of a view are its rows', counted", func(t *testing.T) {
		for name, set := range map[string]store.RepoSet{"everything": everything, "public": publicOnly, "nothing": {}} {
			for _, view := range store.InboxViews() {
				wantRepos := make(map[int64]store.InboxRepository)
				for _, r := range e.pageThrough(t, set, view, query) {
					w := wantRepos[r.RepoID]
					w.RepoID, w.Owner, w.Repo = r.RepoID, r.Owner, r.Repo
					if r.AuthorIsBot {
						w.Bots++
					} else {
						w.People++
					}
					wantRepos[r.RepoID] = w
				}
				got, err := e.reader.InboxRepositories(ctx, set, view, &query)
				if err != nil {
					t.Fatalf("InboxRepositories(%s) = %v", view, err)
				}
				if len(got) != len(wantRepos) {
					t.Errorf("%s of %s: %d repositories, want %d", view, name, len(got), len(wantRepos))
				}
				for _, r := range got {
					if r != wantRepos[r.RepoID] {
						t.Errorf("%s of %s: %+v, want %+v", view, name, r, wantRepos[r.RepoID])
					}
				}
			}
		}
	})

	t.Run("the facts a reason is made from", func(t *testing.T) {
		rows := make(map[pullKey]store.InboxRecord)
		for _, view := range store.InboxViews() {
			for _, r := range e.pageThrough(t, everything, view, query) {
				rows[pullKey{r.RepoID, r.Number}] = r
			}
		}
		if r := rows[pullKey{publicRepoID, 1}]; r.Who != "" || !r.At.Equal(at(10)) {
			t.Errorf("#1: who %q at %v, want asked directly at %v", r.Who, r.At, at(10))
		}
		if r := rows[pullKey{publicRepoID, 2}]; r.Who != "platform" || !r.At.IsZero() {
			t.Errorf("#2: who %q at %v, want through platform at an unknown time", r.Who, r.At)
		}
		if r := rows[pullKey{publicRepoID, 4}]; r.What != "APPROVED" || !r.At.Equal(at(5)) {
			t.Errorf("#4: what %q at %v, want APPROVED at %v", r.What, r.At, at(5))
		}
		if r := rows[pullKey{publicRepoID, 9}]; r.Who != "alice,team:platform" {
			t.Errorf("#9: who %q, want alice,team:platform", r.Who)
		}
		for n, what := range map[int]string{11: "merged", 12: "closed", 13: "approved"} {
			if r := rows[pullKey{publicRepoID, n}]; r.What != what || r.At.IsZero() {
				t.Errorf("#%d: what %q at %v, want %s at a known time", n, r.What, r.At, what)
			}
		}
		r := rows[pullKey{publicRepoID, 6}]
		if r.Owner != "acme" || r.Repo != "widgets" || r.AuthorLogin != "bob" || r.HeadSHA != "head1" ||
			r.ReviewDecision != "CHANGES_REQUESTED" || len(r.Labels) != 1 || r.Labels[0].Name != "bug" {
			t.Errorf("#6 = %+v, want the row as synced", r)
		}
	})

	t.Run("an unknown view is not found", func(t *testing.T) {
		if _, err := e.reader.InboxView(ctx, everything, "assigned", &query); err == nil {
			t.Error("InboxView(assigned) = nil error")
		}
	})
}
