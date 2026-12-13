package activities

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"go.temporal.io/sdk/temporal"

	"github.com/donaldgifford/lore/internal/config"
	"github.com/donaldgifford/lore/internal/github/read"
	"github.com/donaldgifford/lore/internal/github/wire"
	"github.com/donaldgifford/lore/internal/platform/github"
	"github.com/donaldgifford/lore/internal/store"
	"github.com/donaldgifford/lore/internal/store/db"
	"github.com/donaldgifford/lore/internal/workflows"
)

var t0 = time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)

func testActivities(t *testing.T, hcl string) *Activities {
	t.Helper()
	cfg, diags := config.Parse("lore.hcl", []byte(`
app "home" {
  app_id           = 1
  private_key_file = "/k.pem"
}
scope "acme" {
  app     = "home"
  exclude = ["scratch*"]
}
`+hcl))
	if diags.HasErrors() {
		t.Fatalf("config: %v", diags.Diagnostics)
	}
	return New(&Options{Config: cfg, GitHub: NewClients(cfg), Now: func() time.Time { return t0 }})
}

func TestSettle(t *testing.T) {
	tests := []struct {
		name string
		err  error
		// What the activity should say.
		wantGone      bool
		wantRetryAt   time.Time
		wantErr       bool
		wantPermanent bool
	}{
		{name: "no error"},
		{name: "rate limit with a wait", err: &github.RateLimitedError{RetryAfter: 90 * time.Second}, wantRetryAt: t0.Add(90 * time.Second)},
		{name: "rate limit without one", err: &github.RateLimitedError{Secondary: true}, wantRetryAt: t0.Add(defaultSlowDown)},
		{name: "not found", err: fmt.Errorf("read thread: %w", github.ErrNotFound), wantGone: true},
		{name: "installation gone", err: github.ErrInstallationGone, wantGone: true},
		{name: "transient", err: github.ErrTransient, wantErr: true},
		{name: "unauthorized", err: github.ErrUnauthorized, wantErr: true},
		{name: "token permissions", err: github.ErrTokenPermissions, wantErr: true, wantPermanent: true},
		{name: "forbidden", err: github.ErrForbidden, wantErr: true, wantPermanent: true},
		{name: "invalid event", err: fmt.Errorf("append: %w", store.ErrInvalidEvent), wantErr: true, wantPermanent: true},
		{name: "anything else", err: errors.New("connection reset"), wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			a := testActivities(t, "")
			var u workflows.Usage
			gone, err := a.settle(7, nil, &u, tt.err)

			if gone != tt.wantGone || (err != nil) != tt.wantErr || !u.RetryAt.Equal(tt.wantRetryAt) {
				t.Errorf("settle(%v) = gone %v, err %v, retry at %v; want gone %v, error %v, retry at %v",
					tt.err, gone, err, u.RetryAt, tt.wantGone, tt.wantErr, tt.wantRetryAt)
			}
			var app *temporal.ApplicationError
			if got := errors.As(err, &app) && app.NonRetryable(); got != tt.wantPermanent {
				t.Errorf("settle(%v) non-retryable = %v, want %v", tt.err, got, tt.wantPermanent)
			}
		})
	}
}

func TestReadings(t *testing.T) {
	if got := readings(github.Readings{}); got != nil {
		t.Errorf("readings(nothing heard) = %+v, want nil", got)
	}
	got := readings(github.Readings{
		ObservedAt: t0,
		Resources:  map[string]github.Reading{github.ResourceGraphQL: {Remaining: 4990, Reset: t0.Add(time.Hour)}},
	})
	want := workflows.Reading{Remaining: 4990, Reset: t0.Add(time.Hour)}
	if got == nil || !got.ObservedAt.Equal(t0) || got.Resources[workflows.ResourceGraphQL] != want {
		t.Errorf("readings() = %+v, want graphql %+v observed at %v", got, want, t0)
	}
}

func TestScopeEvents(t *testing.T) {
	a := testActivities(t, "")
	owner := wire.User{ID: 9000, Login: "acme", Type: "Organization"}
	listed := []wire.Repository{
		{ID: 1, Name: "api", Owner: owner, Private: true, DefaultBranch: "main"},
		{ID: 2, Name: "scratch-pad", Owner: owner, DefaultBranch: "main"},
		{ID: 3, Name: "web", Owner: owner, DefaultBranch: "trunk"},
		{ID: 4, Name: "new", Owner: owner, DefaultBranch: "main"},
	}
	held := []db.Repo{
		// As listed: no event.
		{ID: 1, OwnerID: 9000, OwnerLogin: "acme", Name: "api", InstallationID: 7, Private: true, DefaultBranch: "main", InScope: true},
		// Held in scope, and the scope block now leaves it out.
		{ID: 2, OwnerID: 9000, OwnerLogin: "acme", Name: "scratch-pad", InstallationID: 7, DefaultBranch: "main", InScope: true},
		// Default branch renamed.
		{ID: 3, OwnerID: 9000, OwnerLogin: "acme", Name: "web", InstallationID: 7, DefaultBranch: "main", InScope: true},
		// No longer listed.
		{ID: 5, OwnerID: 9000, OwnerLogin: "acme", Name: "gone", InstallationID: 7, DefaultBranch: "main", InScope: true},
	}

	type change struct {
		id      int64
		removed bool
		inScope bool
	}
	var got []change
	for _, e := range a.scopeEvents(7, listed, held) {
		switch m := e.Mutation.(type) {
		case *store.RepoUpserted:
			got = append(got, change{id: m.Repo.ID, inScope: m.Repo.InScope})
		case *store.RepoRemoved:
			got = append(got, change{id: m.ID, removed: true})
		}
	}
	want := []change{{id: 2}, {id: 3, inScope: true}, {id: 4, inScope: true}, {id: 5, removed: true}}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("scopeEvents() = %+v, want %+v", got, want)
	}
}

func TestBackfillCursor(t *testing.T) {
	more := read.Page{HasNext: true, EndCursor: "c9"}
	tests := []struct {
		name    string
		phase   string
		page    read.Page
		reached bool
		want    store.RepoSync
	}{
		{name: "next page", phase: phaseOpen, page: more, want: store.RepoSync{State: store.BackfillRunning, Cursor: "open|c9"}},
		{name: "open done", phase: phaseOpen, want: store.RepoSync{State: store.BackfillRunning, Cursor: "closed|"}},
		{
			name: "closed reached since", phase: phaseClosed, page: more, reached: true,
			want: store.RepoSync{State: store.BackfillRunning, Cursor: "tail|"},
		},
		{name: "closed done", phase: phaseClosed, want: store.RepoSync{State: store.BackfillRunning, Cursor: "tail|"}},
		{name: "tail next page", phase: phaseTail, page: more, want: store.RepoSync{State: store.BackfillRunning, Cursor: "tail|c9"}},
		{name: "tail reached the start", phase: phaseTail, page: more, reached: true, want: store.RepoSync{State: store.BackfillDone}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := advance(tt.phase, tt.page, tt.reached)
			if got != tt.want {
				t.Fatalf("advance(%s) = %+v, want %+v", tt.phase, got, tt.want)
			}
			if got.State == store.BackfillDone {
				return
			}
			wantPhase, wantCursor := tt.phase, tt.page.EndCursor
			if !tt.page.HasNext || tt.reached {
				wantPhase, wantCursor = map[string]string{phaseOpen: phaseClosed, phaseClosed: phaseTail}[tt.phase], ""
			}
			if phase, cursor := splitCursor(got.Cursor); phase != wantPhase || cursor != wantCursor {
				t.Errorf("splitCursor(%q) = %q, %q, want %q, %q", got.Cursor, phase, cursor, wantPhase, wantCursor)
			}
		})
	}
	if phase, cursor := splitCursor(""); phase != phaseOpen || cursor != "" {
		t.Errorf(`splitCursor("") = %q, %q, want the beginning`, phase, cursor)
	}
}

func TestPast(t *testing.T) {
	since := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	started := t0
	thread := func(updated time.Time, closed *time.Time) *store.ThreadSynced {
		return &store.ThreadSynced{Thread: store.Thread{UpdatedAt: updated, ClosedAt: closed}}
	}
	before, after := since.Add(-time.Hour), since.Add(time.Hour)
	tests := []struct {
		name        string
		hcl         string
		phase       string
		thread      *store.ThreadSynced
		wantSkip    bool
		wantReached bool
	}{
		{name: "open, however old", hcl: `sync { backfill_since = "2026-01-01" }`, phase: phaseOpen, thread: thread(before, nil)},
		{name: "closed, no bound", phase: phaseClosed, thread: thread(before, &before)},
		{name: "closed since", hcl: `sync { backfill_since = "2026-01-01" }`, phase: phaseClosed, thread: thread(after, &after)},
		{
			name: "closed before, touched since", hcl: `sync { backfill_since = "2026-01-01" }`,
			phase: phaseClosed, thread: thread(after, &before), wantSkip: true,
		},
		{
			name: "not updated since", hcl: `sync { backfill_since = "2026-01-01" }`,
			phase: phaseClosed, thread: thread(before, &before), wantReached: true,
		},
		{name: "tail, updated during the backfill", phase: phaseTail, thread: thread(started.Add(time.Minute), nil)},
		{name: "tail, updated before it", phase: phaseTail, thread: thread(started.Add(-time.Minute), nil), wantReached: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			a := testActivities(t, tt.hcl)
			skip, reached := a.past(tt.phase, tt.thread, started)
			if skip != tt.wantSkip || reached != tt.wantReached {
				t.Errorf("past() = skip %v, reached %v; want %v, %v", skip, reached, tt.wantSkip, tt.wantReached)
			}
		})
	}
}

func TestFailing(t *testing.T) {
	attempt := func(id int64, guid string, status int) github.HookDelivery {
		return github.HookDelivery{ID: id, GUID: guid, StatusCode: status}
	}
	attempts := make([]github.HookDelivery, 0, 7+maxDeliveryAttempts)
	attempts = append(attempts,
		attempt(1, "ok", 202),
		attempt(2, "timed-out", 0),
		attempt(3, "store-down", 503),
		attempt(4, "bad-signature", 401),
		attempt(5, "healed", 503), attempt(6, "healed", 202),
		attempt(7, "store-down", 503),
	)
	for i := range maxDeliveryAttempts {
		attempts = append(attempts, attempt(int64(20+i), "hopeless", 500))
	}

	again := failing(attempts)
	got := make([]string, 0, len(again))
	for _, f := range again {
		got = append(got, fmt.Sprintf("%s:%d-%d", f.last.GUID, f.first.ID, f.last.ID))
	}
	want := []string{"timed-out:2-2", "store-down:3-7"}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("failing() = %v, want %v", got, want)
	}
}

func TestSameInstallation(t *testing.T) {
	held := db.Installation{ID: 7, AccountID: 9000, AccountLogin: "acme", AccountType: organization, RepositorySelection: "all"}
	listed := github.Installation{ID: 7, AccountID: 9000, Account: "acme", AccountType: organization, RepositorySelection: "all"}
	if !sameInstallation(&held, &listed) {
		t.Error("sameInstallation(identical) = false")
	}
	suspended := listed
	suspended.SuspendedAt = t0
	if sameInstallation(&held, &suspended) {
		t.Error("sameInstallation(now suspended) = true")
	}
	if got := storeInstallation("home", &suspended); got.SuspendedAt == nil || !got.SuspendedAt.Equal(t0) || got.App != "home" {
		t.Errorf("storeInstallation() = %+v, want it suspended at %v for app home", got, t0)
	}
	renamed := listed
	renamed.Account = "acme-corp"
	if sameInstallation(&held, &renamed) {
		t.Error("sameInstallation(renamed account) = true")
	}
}
