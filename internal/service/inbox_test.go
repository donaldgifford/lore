package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/donaldgifford/lore/internal/store"
)

var now = time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC)

// principal is a Principal for tests. person is false for one that is
// nobody's.
type principal struct {
	person bool
	err    error
}

func (*principal) Login() string { return "alice" }
func (*principal) Admin() bool   { return false }
func (p *principal) UserID() (int64, bool) {
	return 1, p.person
}

func (p *principal) AllowedRepos(context.Context) (store.RepoSet, error) {
	return store.RepoSet{}, p.err
}

// reader is an InboxReader holding rows, newest first.
type reader struct {
	rows []store.InboxRecord
	last *store.InboxQuery
}

func (r *reader) InboxView(_ context.Context, _ store.RepoSet, _ store.InboxView, q *store.InboxQuery) ([]store.InboxRecord, error) {
	r.last = q
	rows := r.rows
	if q.After != nil {
		for i := range rows {
			if rows[i].Number == q.After.Number {
				rows = rows[i+1:]
				break
			}
		}
	}
	if len(rows) > q.Limit {
		rows = rows[:q.Limit]
	}
	return rows, nil
}

func (*reader) InboxCounts(context.Context, store.RepoSet, *store.InboxQuery) (map[store.InboxView]int, error) {
	return map[store.InboxView]int{store.ViewNeedsReview: 2, store.ViewDone: 5}, nil
}

func (r *reader) InboxRepositories(
	_ context.Context, _ store.RepoSet, _ store.InboxView, q *store.InboxQuery,
) ([]store.InboxRepository, error) {
	r.last = q
	return []store.InboxRepository{{RepoID: 7, People: 1, Bots: 2}}, nil
}

func records(n int) []store.InboxRecord {
	out := make([]store.InboxRecord, 0, n)
	for i := n; i > 0; i-- {
		out = append(out, store.InboxRecord{RepoID: 7, Number: i, UpdatedAt: now.Add(-time.Duration(n-i) * time.Hour)})
	}
	return out
}

func TestCounts(t *testing.T) {
	inbox := NewInbox(&reader{}, func() time.Time { return now })
	got, err := inbox.Counts(t.Context(), &principal{person: true}, Filter{})
	if err != nil {
		t.Fatalf("Counts() error = %v", err)
	}
	if len(got) != len(store.InboxViews()) {
		t.Fatalf("Counts() has %d views, want every one of %d", len(got), len(store.InboxViews()))
	}
	for i, v := range store.InboxViews() {
		if got[i].View != v {
			t.Errorf("Counts()[%d] = %s, want %s: the sidebar's order", i, got[i].View, v)
		}
	}
	if got[0].Count != 2 || got[1].Count != 0 || got[6].Count != 5 {
		t.Errorf("Counts() = %+v, want 2, 0, …, 5", got)
	}
}

func TestViewPages(t *testing.T) {
	r := &reader{rows: records(5)}
	inbox := NewInbox(r, func() time.Time { return now })
	p := &principal{person: true}

	var seen []int
	token := ""
	for page := 0; ; page++ {
		got, err := inbox.View(t.Context(), p, store.ViewMineDrafts, Filter{Owner: "acme", Author: store.AuthorPeople}, token, 2)
		if err != nil {
			t.Fatalf("View() error = %v", err)
		}
		for i := range got.Rows {
			seen = append(seen, got.Rows[i].Number)
			if got.Rows[i].Reason == "" {
				t.Errorf("row %d has no reason", got.Rows[i].Number)
			}
		}
		if token = got.Next; token == "" {
			break
		}
		if page > 5 {
			t.Fatal("View() never reached a last page")
		}
	}
	if len(seen) != 5 || seen[0] != 5 || seen[4] != 1 {
		t.Errorf("paging saw %v, want 5 down to 1 once each", seen)
	}
	if r.last.Owner != "acme" || r.last.Author != store.AuthorPeople || r.last.UserID != 1 || r.last.Login != "alice" {
		t.Errorf("the store was asked %+v, want alice's inbox narrowed to acme", r.last)
	}
	if want := now.Add(-DoneWindow); !r.last.DoneSince.Equal(want) {
		t.Errorf("DoneSince = %v, want %v", r.last.DoneSince, want)
	}
}

func TestRepositories(t *testing.T) {
	r := new(reader)
	inbox := NewInbox(r, func() time.Time { return now })
	got, err := inbox.Repositories(t.Context(), &principal{person: true}, store.ViewDone)
	if err != nil || len(got) != 1 || r.last.UserID != 1 || !r.last.DoneSince.Equal(now.Add(-DoneWindow)) {
		t.Errorf("Repositories() = %+v, %v after asking %+v, want alice's one", got, err, r.last)
	}
	if _, err := inbox.Repositories(t.Context(), &principal{person: true}, "assigned"); !errors.Is(err, ErrUnknownView) {
		t.Errorf("Repositories(assigned) error = %v, want ErrUnknownView", err)
	}
	if _, err := inbox.Repositories(t.Context(), &principal{}, store.ViewDone); !errors.Is(err, ErrNotAPerson) {
		t.Errorf("Repositories() of nobody error = %v, want ErrNotAPerson", err)
	}
}

func TestViewLimits(t *testing.T) {
	r := &reader{rows: records(3)}
	inbox := NewInbox(r, nil)
	for _, tt := range []struct{ limit, want int }{{0, DefaultPageSize}, {-4, DefaultPageSize}, {7, 7}, {5000, MaxPageSize}} {
		if _, err := inbox.View(t.Context(), &principal{person: true}, store.ViewDone, Filter{}, "", tt.limit); err != nil {
			t.Fatalf("View(limit %d) error = %v", tt.limit, err)
		}
		// One more than the page, to learn whether there is another.
		if r.last.Limit != tt.want+1 {
			t.Errorf("View(limit %d) asked the store for %d, want %d", tt.limit, r.last.Limit, tt.want+1)
		}
	}
}

func TestViewRefuses(t *testing.T) {
	revoked := errors.New("revoked")
	tests := []struct {
		name  string
		p     *principal
		view  store.InboxView
		token string
		want  error
	}{
		{name: "an unknown view", p: &principal{person: true}, view: "assigned", want: ErrUnknownView},
		{name: "a principal that is nobody", p: &principal{}, view: store.ViewDone, want: ErrNotAPerson},
		{name: "a token that is not base64", p: &principal{person: true}, view: store.ViewDone, token: "!!", want: ErrBadPageToken},
		{name: "a token of the wrong shape", p: &principal{person: true}, view: store.ViewDone, token: "MS4y", want: ErrBadPageToken},
		{name: "a token with a negative number", p: &principal{person: true}, view: store.ViewDone, token: "MS4yLi0z", want: ErrBadPageToken},
		{name: "a principal whose set cannot be read", p: &principal{person: true, err: revoked}, view: store.ViewDone, want: revoked},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := &reader{rows: records(1)}
			_, err := NewInbox(r, nil).View(t.Context(), tt.p, tt.view, Filter{}, tt.token, 10)
			if !errors.Is(err, tt.want) {
				t.Errorf("View() error = %v, want %v", err, tt.want)
			}
			if r.last != nil {
				t.Error("the store was read for a request that was refused")
			}
		})
	}
	if _, err := NewInbox(&reader{}, nil).Counts(t.Context(), &principal{}, Filter{}); !errors.Is(err, ErrNotAPerson) {
		t.Errorf("Counts() error = %v, want ErrNotAPerson", err)
	}
}

func TestCursorRoundTrips(t *testing.T) {
	// Postgres keeps microseconds: the cursor must not lose or invent any.
	want := store.InboxCursor{UpdatedAt: time.Date(2026, 12, 1, 8, 30, 15, 123456000, time.UTC), RepoID: 99, Number: 4012}
	got, err := decodeCursor(encodeCursor(&want))
	if err != nil {
		t.Fatalf("decodeCursor() error = %v", err)
	}
	if !got.UpdatedAt.Equal(want.UpdatedAt) || got.RepoID != want.RepoID || got.Number != want.Number {
		t.Errorf("decodeCursor(encodeCursor(%+v)) = %+v", want, *got)
	}
}

func TestReason(t *testing.T) {
	at := func(d time.Duration) time.Time { return now.Add(-d) }
	moved := at(22 * time.Hour)
	const day = 24 * time.Hour
	tests := []struct {
		name string
		view store.InboxView
		rec  store.InboxRecord
		want string
	}{
		{name: "asked directly", view: store.ViewNeedsReview, rec: store.InboxRecord{At: at(2 * day)}, want: "requested from you 2d ago"},
		{
			name: "asked through a team", view: store.ViewNeedsReview, rec: store.InboxRecord{Owner: "acme", Who: "platform", At: at(3 * time.Hour)},
			want: "requested from @acme/platform 3h ago",
		},
		{name: "asked, time unknown", view: store.ViewNeedsReview, want: "requested from you"},
		{
			name: "asked a moment ago",
			view: store.ViewNeedsReview,
			rec:  store.InboxRecord{At: at(5 * time.Second)},
			want: "requested from you just now",
		},
		{
			name: "head moved after approval", view: store.ViewChangedSince,
			rec:  store.InboxRecord{What: "APPROVED", At: at(day), HeadChangedAt: &moved},
			want: "head moved 2h after your approval",
		},
		{
			name: "head moved, times unknown",
			view: store.ViewChangedSince,
			rec:  store.InboxRecord{What: "COMMENTED"},
			want: "head moved after your review",
		},
		{
			name: "head moved after changes requested", view: store.ViewChangedSince, rec: store.InboxRecord{What: "CHANGES_REQUESTED"},
			want: "head moved after you requested changes",
		},
		{
			name: "everything wrong", view: store.ViewMineAttention,
			rec:  store.InboxRecord{ReviewDecision: "CHANGES_REQUESTED", ChecksState: "ERROR", Mergeable: "CONFLICTING"},
			want: "changes requested, checks failing, merge conflicts",
		},
		{name: "failing checks", view: store.ViewMineAttention, rec: store.InboxRecord{ChecksState: "FAILURE"}, want: "checks failing"},
		{
			name: "waiting on people and a team", view: store.ViewMineWaiting,
			rec:  store.InboxRecord{Owner: "acme", Who: "team:platform,bob", At: at(4 * day)},
			want: "waiting on @acme/platform, @bob for 4d",
		},
		{name: "waiting on many", view: store.ViewMineWaiting, rec: store.InboxRecord{Who: "a,b,c,d,e"}, want: "waiting on @a, @b, @c, 2 more"},
		{name: "nobody asked", view: store.ViewMineWaiting, want: "no reviewer requested"},
		{name: "ready", view: store.ViewMineReady, rec: store.InboxRecord{ChecksState: "SUCCESS"}, want: "approved, checks passing"},
		{name: "ready without checks", view: store.ViewMineReady, want: "approved"},
		{name: "draft", view: store.ViewMineDrafts, want: "draft, opened by you"},
		{name: "merged", view: store.ViewDone, rec: store.InboxRecord{What: "merged", At: at(40 * time.Minute)}, want: "you merged 40m ago"},
		{name: "approved", view: store.ViewDone, rec: store.InboxRecord{What: "approved", At: at(13 * day)}, want: "you approved 13d ago"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := reason(tt.view, &tt.rec, now); got != tt.want {
				t.Errorf("reason(%s) = %q, want %q", tt.view, got, tt.want)
			}
		})
	}
}
