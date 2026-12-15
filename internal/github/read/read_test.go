package read_test

import (
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"golang.org/x/time/rate"

	"github.com/donaldgifford/lore/internal/github/read"
	"github.com/donaldgifford/lore/internal/platform/github"
	"github.com/donaldgifford/lore/internal/store"
	"github.com/donaldgifford/lore/test/fakegithub"
)

var (
	alice = fakegithub.User{ID: 101, Login: "alice"}
	bob   = fakegithub.User{ID: 102, Login: "bob"}
	t0    = time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)
)

func at(hours int) time.Time { return t0.Add(time.Duration(hours) * time.Hour) }

// newClient is a Client for installation 1 of a fake that serves
// acme/api (10) with the given pull requests.
func newClient(t *testing.T, prs ...fakegithub.PR) (*read.Client, *fakegithub.Server) {
	t.Helper()
	fake := fakegithub.New(t)
	fake.SetInstallations(fakegithub.Installation{ID: 1, Account: "acme", AccountID: 1000})
	fake.SetRepos(fakegithub.Repo{ID: 10, Owner: "acme", OwnerID: 1000, Name: "api", DefaultBranch: "main", InstallationID: 1})
	fake.SetPulls(prs...)

	app, err := github.NewAppClient(1, fake.PEM, fake.BaseURL(), github.WithAppRateLimit(rate.Inf, 1))
	if err != nil {
		t.Fatalf("NewAppClient() error = %v", err)
	}
	token, _, err := app.Mint(t.Context(), 1, read.Permissions(fakegithub.TypeOrganization), nil)
	if err != nil {
		t.Fatalf("Mint() error = %v", err)
	}
	c, err := read.New(token, fake.BaseURL(), github.WithRateLimit(rate.Inf, 1))
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	return c, fake
}

func TestPermissions(t *testing.T) {
	for _, accountType := range []string{fakegithub.TypeOrganization, fakegithub.TypeUser} {
		perms := read.Permissions(accountType)
		for name, level := range perms {
			if level != "read" {
				t.Errorf("Permissions(%s)[%s] = %q, want read", accountType, name, level)
			}
		}
		if _, ok := perms["members"]; ok != (accountType == fakegithub.TypeOrganization) {
			t.Errorf("Permissions(%s) has members = %v", accountType, ok)
		}
	}
}

func TestThread(t *testing.T) {
	merged := at(3)
	c, fake := newClient(t, fakegithub.PR{
		RepoID: 10, Number: 7, Title: "Add the thing", State: fakegithub.StateMerged, Author: alice, MergedBy: &bob,
		BaseRef: "main", HeadRef: "thing", HeadSHA: "abc", CreatedAt: t0, UpdatedAt: at(3), ClosedAt: &merged, MergedAt: &merged,
		Mergeable: fakegithub.MergeableYes, ReviewDecision: fakegithub.ReviewApproved, ChecksState: "SUCCESS",
		Labels:         []fakegithub.Label{{Name: "bug", Color: "ff0000"}},
		RequestedUsers: []fakegithub.User{bob},
		Files:          []fakegithub.File{{Path: "a.go", Status: "MODIFIED", Additions: 3, Deletions: 1}},
		Reviews: []fakegithub.Review{
			{ID: 1, Author: bob, State: fakegithub.ReviewCommented, SubmittedAt: at(1)},
			{ID: 2, Author: bob, State: fakegithub.ReviewApproved, SubmittedAt: at(2), CommitSHA: "abc"},
		},
		Comments: []fakegithub.Comment{{ID: 5, Author: alice, Body: "ping", CreatedAt: at(1), UpdatedAt: at(1)}},
	})

	snap, cost, err := c.Thread(t.Context(), "acme", "api", 7)
	if err != nil || snap == nil {
		t.Fatalf("Thread() = %v, %v, want a snapshot", snap, err)
	}
	th := snap.Thread
	if snap.Repo != (read.RepoRef{ID: 10, Owner: "acme", Name: "api"}) || th.Number != 7 || th.Title != "Add the thing" {
		t.Errorf("Thread() = %+v of %+v, want acme/api#7", th.Thread, snap.Repo)
	}
	if th.MergedAt == nil || !th.MergedAt.Equal(merged) || th.HeadSHA != "abc" {
		t.Errorf("Thread() merged at %v with head %q, want %v and abc", th.MergedAt, th.HeadSHA, merged)
	}
	if len(th.Labels) != 1 || len(th.Files) != 1 || th.Files[0].Path != "a.go" || snap.MoreFiles.HasNext {
		t.Errorf("Thread() labels %+v, files %+v, more files %+v; want one of each and no more", th.Labels, th.Files, snap.MoreFiles)
	}
	if len(snap.Reviews) != 1 || snap.ReviewCount != 2 || snap.Comments != 1 {
		t.Errorf("Thread() latest reviews %d, reviews %d, comments %d; want 1, 2, 1", len(snap.Reviews), snap.ReviewCount, snap.Comments)
	}
	if cost.Cost < 1 {
		t.Errorf("Thread() cost = %+v, want what GitHub charged", cost)
	}
	if got := fake.GraphQLCalls(fakegithub.OpThread); got != 1 {
		t.Errorf("Thread queries = %d, want 1 for everything a sync needs", got)
	}

	if snap, _, err := c.Thread(t.Context(), "acme", "api", 99); snap != nil || err != nil {
		t.Errorf("Thread(no such pull request) = %v, %v, want nil, nil", snap, err)
	}
	if _, _, err := c.Thread(t.Context(), "acme", "hidden", 1); !errors.Is(err, github.ErrNotFound) {
		t.Errorf("Thread(no such repository) error = %v, want ErrNotFound", err)
	}
	if got := fake.Writes(); len(got) != 0 {
		t.Errorf("requests that write = %+v, want none", got)
	}
}

func TestThreadFilesPage(t *testing.T) {
	files := make([]fakegithub.File, 130)
	for i := range files {
		files[i] = fakegithub.File{Path: fmt.Sprintf("f%03d.go", i), Status: "ADDED", Additions: 1}
	}
	c, _ := newClient(t, fakegithub.PR{RepoID: 10, Number: 1, Author: alice, CreatedAt: t0, UpdatedAt: t0, Files: files})

	snap, _, err := c.Thread(t.Context(), "acme", "api", 1)
	if err != nil || snap == nil {
		t.Fatalf("Thread() = %v, %v", snap, err)
	}
	got := slices.Clone(snap.Thread.Files)
	for page := snap.MoreFiles; page.HasNext; {
		var more []store.File
		more, page, _, err = c.ThreadFiles(t.Context(), "acme", "api", 1, page.EndCursor)
		if err != nil {
			t.Fatalf("ThreadFiles() error = %v", err)
		}
		got = append(got, more...)
	}
	if len(got) != len(files) || got[0].Path != "f000.go" || got[len(got)-1].Path != "f129.go" {
		t.Errorf("files read = %d, want all %d in order", len(got), len(files))
	}
	if len(snap.Thread.Files) >= len(files) {
		t.Errorf("first page held %d files, want fewer than %d", len(snap.Thread.Files), len(files))
	}
}

func TestPulls(t *testing.T) {
	closed := at(2)
	c, _ := newClient(t,
		fakegithub.PR{RepoID: 10, Number: 1, Author: alice, CreatedAt: t0, UpdatedAt: at(1)},
		fakegithub.PR{RepoID: 10, Number: 2, Author: alice, State: fakegithub.StateClosed, CreatedAt: t0, UpdatedAt: at(2), ClosedAt: &closed},
		fakegithub.PR{
			RepoID: 10, Number: 3, Author: alice, State: fakegithub.StateMerged,
			CreatedAt: t0, UpdatedAt: at(3), ClosedAt: &closed, MergedAt: &closed,
		},
		fakegithub.PR{RepoID: 10, Number: 4, Author: bob, CreatedAt: t0, UpdatedAt: at(4)},
	)
	tests := []struct {
		name   string
		states []string
		want   []int
	}{
		{name: "every state, newest first", want: []int{4, 3, 2, 1}},
		{name: "open", states: []string{read.PullOpen}, want: []int{4, 1}},
		{name: "closed and merged", states: []string{read.PullClosed, read.PullMerged}, want: []int{3, 2}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got []int
			after := ""
			for {
				snaps, page, _, err := c.Pulls(t.Context(), "acme", "api", tt.states, 1, after)
				if err != nil {
					t.Fatalf("Pulls() error = %v", err)
				}
				for i := range snaps {
					got = append(got, snaps[i].Thread.Number)
				}
				if !page.HasNext {
					break
				}
				after = page.EndCursor
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("Pulls(%v) = %v, want %v", tt.states, got, tt.want)
			}
		})
	}
}

func TestUpdatedThreads(t *testing.T) {
	c, _ := newClient(t,
		fakegithub.PR{RepoID: 10, Number: 1, Author: alice, CreatedAt: t0, UpdatedAt: at(1)},
		fakegithub.PR{RepoID: 10, Number: 2, Author: alice, CreatedAt: t0, UpdatedAt: at(5)},
	)
	q := fmt.Sprintf("is:pr user:acme updated:%s..%s sort:updated-asc", at(4).Format(time.RFC3339), at(6).Format(time.RFC3339))
	res, _, err := c.UpdatedThreads(t.Context(), q, 50, "")
	if err != nil {
		t.Fatalf("UpdatedThreads() error = %v", err)
	}
	want := read.Updated{Repo: read.RepoRef{ID: 10, Owner: "acme", Name: "api"}, Number: 2, UpdatedAt: at(5)}
	if res.Total != 1 || len(res.Threads) != 1 || res.Threads[0] != want {
		t.Errorf("UpdatedThreads(%q) = %+v, want only %+v", q, res, want)
	}
}

// TestObserved: every answer says what is left, and the client keeps it,
// so the budget stays current without a call of its own.
func TestObserved(t *testing.T) {
	c, fake := newClient(t, fakegithub.PR{RepoID: 10, Number: 1, Author: alice, CreatedAt: t0, UpdatedAt: t0})
	if got := c.Observed(); len(got.Resources) != 0 || !got.ObservedAt.IsZero() {
		t.Errorf("Observed() before any call = %+v, want nothing", got)
	}

	if _, _, err := c.Thread(t.Context(), "acme", "api", 1); err != nil {
		t.Fatalf("Thread() error = %v", err)
	}
	if _, _, err := c.Repositories(t.Context(), 1); err != nil {
		t.Fatalf("Repositories() error = %v", err)
	}
	got := c.Observed()
	gql, core := got.Resources[github.ResourceGraphQL], got.Resources[github.ResourceCore]
	if gql.Reset.IsZero() || gql.Remaining <= 0 {
		t.Errorf("Observed() graphql = %+v, want what the answer said was left", gql)
	}
	if core.Limit <= 0 || core.Remaining <= 0 || core.Remaining > core.Limit || core.Reset.IsZero() {
		t.Errorf("Observed() core = %+v, want the answer's rate limit headers", core)
	}
	if got.ObservedAt.IsZero() {
		t.Error("Observed() has no observation time")
	}
	if n := fake.RateReads(); n != 0 {
		t.Errorf("reads of /rate_limit = %d, want 0", n)
	}
}

func TestListings(t *testing.T) {
	c, fake := newClient(t, fakegithub.PR{
		RepoID: 10, Number: 1, Author: alice, CreatedAt: t0, UpdatedAt: at(2),
		Reviews:  []fakegithub.Review{{ID: 1, Author: bob, State: fakegithub.ReviewApproved, SubmittedAt: at(1)}},
		Comments: []fakegithub.Comment{{ID: 5, Author: alice, Body: "ping", CreatedAt: at(1), UpdatedAt: at(1)}},
		ReviewComments: []fakegithub.ReviewComment{
			{ID: 9, ReviewID: 1, Author: bob, Body: "nit", Path: "a.go", Line: 3, CreatedAt: at(1), UpdatedAt: at(1)},
		},
	})
	fake.SetTeams(fakegithub.Team{ID: 40, Org: "acme", Slug: "core", Name: "Core", Members: []fakegithub.User{alice, bob}})
	ctx := t.Context()

	repos, next, err := c.Repositories(ctx, 0)
	if err != nil || next != 0 || len(repos) != 1 || repos[0].ID != 10 {
		t.Errorf("Repositories() = %+v, next %d, %v; want acme/api and no next page", repos, next, err)
	}
	comments, _, err := c.IssueComments(ctx, "acme", "api", 1, 1)
	if err != nil || len(comments) != 1 || comments[0].ID != 5 {
		t.Errorf("IssueComments() = %+v, %v; want comment 5", comments, err)
	}
	reviews, _, err := c.Reviews(ctx, "acme", "api", 1, 1)
	if err != nil || len(reviews) != 1 || reviews[0].ID != 1 {
		t.Errorf("Reviews() = %+v, %v; want review 1", reviews, err)
	}
	reviewComments, _, err := c.ReviewComments(ctx, "acme", "api", 1, 1)
	if err != nil || len(reviewComments) != 1 || reviewComments[0].ID != 9 {
		t.Errorf("ReviewComments() = %+v, %v; want comment 9", reviewComments, err)
	}
	teams, _, err := c.Teams(ctx, "acme", 1)
	if err != nil || len(teams) != 1 || teams[0].Slug != "core" {
		t.Errorf("Teams() = %+v, %v; want core", teams, err)
	}
	members, _, err := c.TeamMembers(ctx, "acme", "core", 1)
	if err != nil || len(members) != 2 {
		t.Errorf("TeamMembers() = %+v, %v; want alice and bob", members, err)
	}
	if got := fake.Writes(); len(got) != 0 {
		t.Errorf("requests that write = %+v, want none", got)
	}
}

func TestIssue(t *testing.T) {
	closed := at(2)
	c, fake := newClient(t)
	fake.SetIssues(fakegithub.Issue{
		RepoID: 10, Number: 8, Title: "It breaks", Body: "steps", State: fakegithub.StateClosed,
		StateReason: fakegithub.ReasonNotPlanned, Author: alice, CreatedAt: t0, UpdatedAt: at(2), ClosedAt: &closed,
		Labels:    []fakegithub.Label{{Name: "bug", Color: "ff0000"}},
		Assignees: []fakegithub.User{bob},
		Comments:  []fakegithub.Comment{{ID: 5, Author: bob, Body: "seen", CreatedAt: at(1), UpdatedAt: at(1)}},
	})

	snap, cost, err := c.Issue(t.Context(), "acme", "api", 8)
	if err != nil || snap == nil {
		t.Fatalf("Issue() = %v, %v, want a snapshot", snap, err)
	}
	th := snap.Thread
	if !th.IsIssue() || th.Number != 8 || th.Title != "It breaks" || th.State != store.StateClosed || th.StateReason != "not_planned" {
		t.Errorf("Issue() = %+v, want closed issue 8, not planned", th.Thread)
	}
	if th.Author == nil || th.Author.Login != alice.Login || th.ClosedAt == nil || !th.ClosedAt.Equal(closed) {
		t.Errorf("Issue() author %+v, closed %v; want alice at %v", th.Author, th.ClosedAt, closed)
	}
	if len(th.Labels) != 1 || len(th.Assignees) != 1 || th.CommentsCount != 1 || snap.Comments != 1 {
		t.Errorf("Issue() labels %d, assignees %d, comments %d/%d; want 1 each", len(th.Labels), len(th.Assignees), th.CommentsCount, snap.Comments)
	}
	if len(th.Files) != 0 || len(th.ReviewRequests) != 0 || snap.ReviewCount != 0 {
		t.Errorf("Issue() has a pull request's files %v or review requests %v", th.Files, th.ReviewRequests)
	}
	if cost.Cost < 1 || fake.GraphQLCalls(fakegithub.OpIssue) != 1 {
		t.Errorf("Issue() cost %+v in %d queries, want one charged query", cost, fake.GraphQLCalls(fakegithub.OpIssue))
	}
	if snap, _, err := c.Issue(t.Context(), "acme", "api", 99); snap != nil || err != nil {
		t.Errorf("Issue(no such issue) = %v, %v, want nil, nil", snap, err)
	}
	// GitHub answers NOT_FOUND for a pull request at an issue's number:
	// the repository is there, the pull request is not.
	if snap, _, err := c.Thread(t.Context(), "acme", "api", 8); snap != nil || err != nil {
		t.Errorf("Thread(an issue's number) = %v, %v, want nil, nil", snap, err)
	}
	if _, _, err := c.Issue(t.Context(), "acme", "hidden", 8); !errors.Is(err, github.ErrNotFound) {
		t.Errorf("Issue(no such repository) error = %v, want ErrNotFound", err)
	}
}
