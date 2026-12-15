package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/donaldgifford/lore/internal/api/gen"
	"github.com/donaldgifford/lore/internal/auth"
	"github.com/donaldgifford/lore/internal/service"
	"github.com/donaldgifford/lore/internal/store"
)

// signedIn resolves goodSession to a person.
type signedIn struct{ fakeAuth }

func (*signedIn) Resolve(_ context.Context, id string) (*auth.Person, error) {
	if id != goodSession {
		return nil, auth.ErrNoSession
	}
	return &auth.Person{ID: 7, Name: "Alice"}, nil
}

// fakeInbox records what it was asked and answers with what it holds.
type fakeInbox struct {
	err    error
	page   service.Page
	repos  []store.InboxRepository
	view   store.InboxView
	filter service.Filter
	token  string
	limit  int
	asker  auth.Principal
}

func (f *fakeInbox) Counts(_ context.Context, p auth.Principal, filter service.Filter) ([]service.ViewCount, error) {
	f.asker, f.filter = p, filter
	return []service.ViewCount{{View: store.ViewNeedsReview, Count: 3}, {View: store.ViewDone}}, f.err
}

func (f *fakeInbox) View(
	_ context.Context, p auth.Principal, view store.InboxView, filter service.Filter, token string, limit int,
) (service.Page, error) {
	f.asker, f.view, f.filter, f.token, f.limit = p, view, filter, token, limit
	return f.page, f.err
}

func (f *fakeInbox) Repositories(_ context.Context, p auth.Principal, view store.InboxView) ([]store.InboxRepository, error) {
	f.asker, f.view = p, view
	return f.repos, f.err
}

func inboxServer(inbox Inbox) http.Handler {
	return NewServer(&Options{Auth: new(signedIn), Inbox: inbox}).Handler()
}

func TestGetInbox(t *testing.T) {
	inbox := new(fakeInbox)
	rec := do(t, inboxServer(inbox), http.MethodGet, BasePath+"/inbox?owner=acme&repo=web&author=people", goodSession, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /inbox = %d %s, want 200", rec.Code, rec.Body)
	}
	var got gen.Inbox
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Views) != 2 || got.Views[0].Id != "needs-review" || got.Views[0].Count != 3 || got.Views[1].Count != 0 {
		t.Errorf("GET /inbox = %+v, want needs-review 3 then done 0", got.Views)
	}
	if inbox.filter != (service.Filter{Owner: "acme", Repo: "web", Author: store.AuthorPeople}) {
		t.Errorf("the service was asked with %+v, want acme/web", inbox.filter)
	}
	if id, ok := inbox.asker.UserID(); !ok || id != 7 {
		t.Errorf("the service was asked for user %d, want the session's 7", id)
	}
}

func TestListView(t *testing.T) {
	moved := time.Date(2026, 12, 1, 9, 0, 0, 0, time.FixedZone("x", 3600))
	inbox := &fakeInbox{page: service.Page{
		Next: "next-token",
		Rows: []service.Row{
			{Reason: "requested from you 2d ago", InboxRecord: store.InboxRecord{
				RepoID: 5, Owner: "acme", Repo: "web", Number: 42, Title: "Fix it", State: "open",
				AuthorLogin: "renovate[bot]", AuthorIsBot: true, HeadSHA: "abc", Additions: 3, Deletions: 1, ChangedFiles: 2,
				ReviewDecision: "CHANGES_REQUESTED", ChecksState: "ERROR", UpdatedAt: moved,
				Labels: []store.InboxLabel{{Name: "bug", Color: "d73a4a"}},
			}},
			{InboxRecord: store.InboxRecord{RepoID: 5, Number: 43, State: "open", ChecksState: "SOMETHING_NEW"}},
		},
	}}
	path := BasePath + "/inbox/needs-review?page_token=tok&limit=25&owner=acme&author=bots"
	rec := do(t, inboxServer(inbox), http.MethodGet, path, goodSession, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /inbox/needs-review = %d %s, want 200", rec.Code, rec.Body)
	}
	if inbox.view != store.ViewNeedsReview || inbox.token != "tok" || inbox.limit != 25 ||
		inbox.filter != (service.Filter{Owner: "acme", Author: store.AuthorBots}) {
		t.Errorf("the service was asked for %s token %q limit %d filter %+v", inbox.view, inbox.token, inbox.limit, inbox.filter)
	}
	var got gen.InboxPage
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.NextPageToken == nil || *got.NextPageToken != "next-token" || len(got.Items) != 2 {
		t.Fatalf("page = %+v, want two items and a next token", got)
	}
	row := got.Items[0]
	if row.Repository != (gen.RepositoryRef{Id: 5, Owner: "acme", Name: "web"}) || row.Number != 42 || !row.Author.Bot ||
		row.Checks != gen.InboxRowChecksFailing || row.ReviewDecision != gen.InboxRowReviewDecisionChangesRequested ||
		row.Reason != "requested from you 2d ago" || len(row.Labels) != 1 || row.ChangedFiles != 2 {
		t.Errorf("row = %+v", row)
	}
	if !row.LastActivityAt.Equal(moved) || row.LastActivityAt.Location() != time.UTC {
		t.Errorf("last_activity_at = %v, want %v in UTC", row.LastActivityAt, moved.UTC())
	}
	// What GitHub has not said, or says in a word this build does not
	// know, is "none", and a row with no labels has an empty list.
	bare := got.Items[1]
	if bare.Checks != gen.InboxRowChecksNone || bare.ReviewDecision != gen.InboxRowReviewDecisionNone || bare.Labels == nil {
		t.Errorf("bare row = %+v, want none, none and []", bare)
	}
}

func TestListViewRepositories(t *testing.T) {
	inbox := &fakeInbox{repos: []store.InboxRepository{{RepoID: 5, Owner: "acme", Repo: "web", People: 2, Bots: 40}}}
	rec := do(t, inboxServer(inbox), http.MethodGet, BasePath+"/inbox/needs-review/repositories", goodSession, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /inbox/needs-review/repositories = %d %s, want 200", rec.Code, rec.Body)
	}
	var got gen.InboxRepositories
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	want := gen.InboxRepository{Repository: gen.RepositoryRef{Id: 5, Owner: "acme", Name: "web"}, People: 2, Bots: 40}
	if inbox.view != store.ViewNeedsReview || len(got.Items) != 1 || got.Items[0] != want {
		t.Errorf("repositories of %s = %+v, want needs-review and %+v", inbox.view, got.Items, want)
	}
}

func TestInboxRefusesAnUnknownAuthor(t *testing.T) {
	for _, path := range []string{"/inbox?author=robots", "/inbox/needs-review?author=robots"} {
		rec := do(t, inboxServer(new(fakeInbox)), http.MethodGet, BasePath+path, goodSession, "")
		if rec.Code != http.StatusBadRequest {
			t.Errorf("GET %s = %d, want 400", path, rec.Code)
		}
	}
}

func TestInboxFailures(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want int
		code Code
	}{
		{name: "unknown view", err: service.ErrUnknownView, want: http.StatusNotFound, code: CodeNotFound},
		{name: "bad page token", err: service.ErrBadPageToken, want: http.StatusBadRequest, code: CodeBadRequest},
		{name: "not a person", err: service.ErrNotAPerson, want: http.StatusForbidden, code: CodeForbidden},
		{
			name: "the store is down",
			err:  errors.New("connection refused: postgres://secret"),
			want: http.StatusServiceUnavailable,
			code: CodeUnavailable,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := inboxServer(&fakeInbox{err: tt.err})
			for _, path := range []string{"/inbox", "/inbox/done"} {
				rec := do(t, h, http.MethodGet, BasePath+path, goodSession, "")
				if rec.Code != tt.want || problemCode(t, rec) != string(tt.code) {
					t.Errorf("GET %s = %d %s, want %d %s", path, rec.Code, rec.Body, tt.want, tt.code)
				}
				if got := rec.Body.String(); strings.Contains(got, "postgres://") || strings.Contains(got, "connection refused") {
					t.Errorf("GET %s leaked the error: %s", path, got)
				}
			}
		})
	}

	t.Run("no session", func(t *testing.T) {
		for _, path := range []string{"/inbox", "/inbox/done"} {
			if rec := do(t, inboxServer(new(fakeInbox)), http.MethodGet, BasePath+path, "", ""); rec.Code != http.StatusUnauthorized {
				t.Errorf("GET %s without a session = %d, want 401", path, rec.Code)
			}
		}
	})
	t.Run("a limit out of range", func(t *testing.T) {
		rec := do(t, inboxServer(new(fakeInbox)), http.MethodGet, BasePath+"/inbox/done?limit=abc", goodSession, "")
		if rec.Code != http.StatusBadRequest {
			t.Errorf("GET /inbox/done?limit=abc = %d, want 400", rec.Code)
		}
	})
	t.Run("no inbox configured", func(t *testing.T) {
		rec := do(t, inboxServer(nil), http.MethodGet, BasePath+"/inbox", goodSession, "")
		if rec.Code != http.StatusServiceUnavailable {
			t.Errorf("GET /inbox = %d, want 503", rec.Code)
		}
	})
}
