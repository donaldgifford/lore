package service

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"net/url"
	"strings"
	"testing"
	"time"

	"golang.org/x/time/rate"

	"github.com/donaldgifford/lore/internal/github/user"
	"github.com/donaldgifford/lore/internal/platform/github"
	"github.com/donaldgifford/lore/internal/store"
	"github.com/donaldgifford/lore/test/fakegithub"
)

const (
	headSHA = "d31467b0000000000000000000000000000000aa"
	baseSHA = "ba5e000000000000000000000000000000000000"
)

// pulls is a ReviewReader holding acme/api#1 and #2. hidden makes every
// pull request one the caller may not see.
type pulls struct {
	hidden   bool
	head     string
	comments []store.ReviewComment
	// mine is the caller's own review of every pull request.
	mine *store.ViewerReview
}

func (r *pulls) PullByName(_ context.Context, _ store.RepoSet, owner, repo string, number int) (store.PullRecord, error) {
	if r.hidden || !strings.EqualFold(owner, "acme") || !strings.EqualFold(repo, "api") || number > 2 {
		return store.PullRecord{}, store.ErrNotFound
	}
	head := r.head
	if head == "" {
		head = headSHA
	}
	return store.PullRecord{
		RepoID: 10, Owner: "acme", Repo: "api", Number: number, AuthorID: 1, BaseSHA: baseSHA, HeadSHA: head,
	}, nil
}

func (*pulls) CanPush(context.Context, store.RepoSet, int64, int64) (bool, error) { return true, nil }

func (r *pulls) ViewerReview(context.Context, store.RepoSet, int64, int64, int) (*store.ViewerReview, error) {
	return r.mine, nil
}

func (r *pulls) ReviewComments(context.Context, store.RepoSet, int64, int) ([]store.ReviewComment, error) {
	return r.comments, nil
}

// state is a ReviewState in memory.
type state struct {
	drafts map[store.ReviewKey]store.Draft
	viewed map[store.ReviewKey]map[string]bool
}

func newState() *state {
	return &state{drafts: make(map[store.ReviewKey]store.Draft), viewed: make(map[store.ReviewKey]map[string]bool)}
}

func (s *state) Draft(_ context.Context, k store.ReviewKey) (store.Draft, error) {
	return s.drafts[k], nil
}

func (s *state) SaveDraft(_ context.Context, k store.ReviewKey, d *store.Draft, at time.Time) error {
	if d.Empty() {
		delete(s.drafts, k)
		return nil
	}
	s.drafts[k] = store.Draft{Body: d.Body, Comments: d.Comments, UpdatedAt: at}
	return nil
}

func (s *state) Viewed(_ context.Context, k store.ReviewKey) ([]string, error) {
	out := make([]string, 0, len(s.viewed[k]))
	for path := range s.viewed[k] {
		out = append(out, path)
	}
	return out, nil
}

func (s *state) SetViewed(_ context.Context, k store.ReviewKey, path string, viewed bool, _ time.Time) error {
	if s.viewed[k] == nil {
		s.viewed[k] = make(map[string]bool)
	}
	if viewed {
		s.viewed[k][path] = true
	} else {
		delete(s.viewed[k], path)
	}
	return nil
}

// asAlice is a UserTokens that calls the fake GitHub with alice's token
// and counts the calls.
type asAlice struct {
	gh    *user.Client
	calls int
	// users is the ids Do was asked to act as.
	users []int64
}

func (a *asAlice) Do(ctx context.Context, userID int64, fn func(context.Context, *user.Client) error) error {
	a.calls++
	a.users = append(a.users, userID)
	return fn(ctx, a.gh)
}

var patch = "@@ -1 +1 @@\n-old\n+new"

// reviewOf returns a Review over a fake GitHub that serves acme/api#1,
// and #2 whose diff is too large, to alice.
func reviewOf(t *testing.T, reader *pulls) (*Review, *asAlice, *fakegithub.Server, *time.Time) {
	t.Helper()
	fake := fakegithub.New(t)
	fake.SetInstallations(fakegithub.Installation{ID: 1, Account: "acme", AccountID: 1000})
	fake.SetRepos(fakegithub.Repo{ID: 10, Owner: "acme", OwnerID: 1000, Name: "api", Private: true, InstallationID: 1})
	fake.SetPeople(fakegithub.Person{
		User: fakegithub.User{ID: 1, Login: "alice"}, Roles: map[int64]string{10: fakegithub.RolePull},
	})
	files := []fakegithub.File{
		{Path: "a.go", Status: "MODIFIED", Additions: 1, Deletions: 1, Patch: patch},
		{Path: "new.go", Status: "ADDED", Additions: 1, Patch: "@@ -0,0 +1 @@\n+package a"},
		{Path: "big.bin", Status: "MODIFIED", Additions: 9000},
	}
	fake.SetPulls(
		fakegithub.PR{RepoID: 10, Number: 1, Files: files},
		fakegithub.PR{RepoID: 10, Number: 2, Files: files, DiffTooLarge: true},
	)
	fake.SignIn("alice")
	id, secret := fake.OAuthClient()
	oauth, err := user.NewOAuth(id, secret, fake.BaseURL())
	if err != nil {
		t.Fatalf("NewOAuth() error = %v", err)
	}
	const verifier = "a-pkce-verifier-of-at-least-forty-three-characters"
	sum := sha256.Sum256([]byte(verifier))
	q := url.Values{
		"client_id": {id}, "redirect_uri": {"https://lore.test/cb"}, "state": {"s"},
		"code_challenge": {base64.RawURLEncoding.EncodeToString(sum[:])}, "code_challenge_method": {"S256"},
	}
	code := fake.Authorize(t, oauth.AuthorizeURL()+"?"+q.Encode()).Query().Get("code")
	tok, err := oauth.Exchange(t.Context(), code, verifier, "https://lore.test/cb")
	if err != nil {
		t.Fatalf("Exchange() error = %v", err)
	}
	gh, err := user.New(tok.Access, fake.BaseURL(), github.WithRateLimit(rate.Inf, 1))
	if err != nil {
		t.Fatalf("user.New() error = %v", err)
	}
	clock := now
	tokens := &asAlice{gh: gh}
	return NewReview(&ReviewOptions{
		Reader: reader, State: newState(), Tokens: tokens, Now: func() time.Time { return clock },
	}), tokens, fake, &clock
}

var api1 = PullRef{Owner: "acme", Repo: "api", Number: 1}

func TestPull(t *testing.T) {
	review, _, _, _ := reviewOf(t, &pulls{})
	got, err := review.Pull(t.Context(), &principal{person: true}, api1)
	if err != nil {
		t.Fatalf("Pull() error = %v", err)
	}
	if !got.IsAuthor || got.URL != "https://github.com/acme/api/pull/1" {
		t.Errorf("Pull() = author %t at %s, want the author at https://github.com/acme/api/pull/1", got.IsAuthor, got.URL)
	}
	if got.Mine != nil {
		t.Errorf("Pull() says the caller reviewed it (%+v), and they have not", got.Mine)
	}
	mine := &store.ViewerReview{State: store.ReviewApproved, CommitSHA: headSHA}
	reviewed, _, _, _ := reviewOf(t, &pulls{mine: mine})
	if got, err := reviewed.Pull(t.Context(), &principal{person: true}, api1); err != nil || got.Mine != mine {
		t.Errorf("Pull() after the caller approved = %+v, %v; want their approval", got, err)
	}
	if _, err := review.Pull(t.Context(), &principal{}, api1); !errors.Is(err, ErrNotAPerson) {
		t.Errorf("Pull() for no person: error = %v, want ErrNotAPerson", err)
	}
	if _, err := review.Pull(
		t.Context(),
		&principal{person: true},
		PullRef{Owner: "acme", Repo: "api", Number: 9},
	); !errors.Is(
		err,
		store.ErrNotFound,
	) {
		t.Errorf("Pull(#9) error = %v, want ErrNotFound", err)
	}
}

func TestDiffIsReadAsThePersonAndCached(t *testing.T) {
	reader := &pulls{}
	review, tokens, fake, clock := reviewOf(t, reader)
	ctx, alice := t.Context(), &principal{person: true}

	first, err := review.Diff(ctx, alice, api1)
	if err != nil {
		t.Fatalf("Diff() error = %v", err)
	}
	if !strings.Contains(first.Patch, "diff --git a/a.go b/a.go") || first.Partial || first.HeadSHA != headSHA {
		t.Errorf("Diff() = %+v, want the whole diff at the head", first)
	}
	if first.URL != "https://github.com/acme/api/pull/1/files" {
		t.Errorf("Diff().URL = %s", first.URL)
	}
	if len(tokens.users) != 1 || tokens.users[0] != 1 {
		t.Errorf("GitHub was called as %v, want once as user 1", tokens.users)
	}
	var diffs int
	for _, r := range fake.Requests() {
		if r.Path == "/repos/acme/api/pulls/1" {
			diffs++
		}
	}
	if diffs != 1 {
		t.Errorf("the fake saw %d diff requests, want 1", diffs)
	}

	if _, err := review.Diff(ctx, alice, api1); err != nil || tokens.calls != 1 {
		t.Errorf("a second Diff(): error = %v after %d calls to GitHub, want the cached copy", err, tokens.calls)
	}

	// A new head is a new diff.
	reader.head = "feedface00000000000000000000000000000000"
	if _, err := review.Diff(ctx, alice, api1); err != nil || tokens.calls != 2 {
		t.Errorf("Diff() after a push: error = %v after %d calls to GitHub, want 2", err, tokens.calls)
	}
	reader.head = ""

	*clock = clock.Add(DiffCacheTTL)
	if _, err := review.Diff(ctx, alice, api1); err != nil || tokens.calls != 3 {
		t.Errorf("Diff() after the cache's lifetime: error = %v after %d calls to GitHub, want 3", err, tokens.calls)
	}
}

// TestCachedDiffIsNotServedPastTheAccessCheck is the criterion: someone
// who may not see the repository gets nothing, though a copy of the
// diff is in memory.
func TestCachedDiffIsNotServedPastTheAccessCheck(t *testing.T) {
	reader := &pulls{}
	review, tokens, fake, _ := reviewOf(t, reader)
	ctx, alice := t.Context(), &principal{person: true}
	if _, err := review.Diff(ctx, alice, api1); err != nil {
		t.Fatalf("Diff() error = %v", err)
	}

	reader.hidden = true
	if got, err := review.Diff(ctx, alice, api1); !errors.Is(err, store.ErrNotFound) || got != nil {
		t.Errorf("Diff() after losing the repository = %+v, %v, want ErrNotFound", got, err)
	}
	if tokens.calls != 1 {
		t.Errorf("GitHub was called %d times, want 1: a refused read asks nobody", tokens.calls)
	}
	failing := &principal{person: true, err: errors.New("store down")}
	if got, err := review.Diff(ctx, failing, api1); err == nil || got != nil {
		t.Errorf("Diff() with no repository set = %+v, %v, want the error", got, err)
	}

	// GitHub is asked as the person, so its refusal counts when lore's
	// own listing is behind.
	reader.hidden, reader.head = false, "feedface00000000000000000000000000000000"
	fake.SetRole("alice", 10, "")
	if _, err := review.Diff(ctx, alice, api1); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("Diff() when GitHub refuses the person: error = %v, want ErrNotFound", err)
	}
}

func TestDiffFallsBackToTheFilesListing(t *testing.T) {
	review, tokens, _, _ := reviewOf(t, &pulls{})
	ctx, alice := t.Context(), &principal{person: true}
	got, err := review.Diff(ctx, alice, PullRef{Owner: "acme", Repo: "api", Number: 2})
	if err != nil {
		t.Fatalf("Diff(#2) error = %v", err)
	}
	want := "diff --git a/a.go b/a.go\n--- a/a.go\n+++ b/a.go\n" + patch + "\n" +
		"diff --git a/new.go b/new.go\nnew file mode 100644\n--- /dev/null\n+++ b/new.go\n@@ -0,0 +1 @@\n+package a\n"
	if !got.Partial || got.Patch != want {
		t.Errorf("Diff(#2) = partial %t, patch %q, want partial with %q", got.Partial, got.Patch, want)
	}
	if len(got.Omitted) != 1 || got.Omitted[0] != (OmittedFile{Path: "big.bin", Status: "modified", Additions: 9000}) {
		t.Errorf("Diff(#2).Omitted = %+v, want big.bin", got.Omitted)
	}
	if got.MoreFiles {
		t.Error("Diff(#2).MoreFiles = true for three files")
	}
	if _, err := review.Diff(ctx, alice, PullRef{Owner: "acme", Repo: "api", Number: 2}); err != nil || tokens.calls != 1 {
		t.Errorf("a second Diff(#2): error = %v after %d calls, want the cached copy", err, tokens.calls)
	}
	// #1 is between the same commits here, so it is the same text: the
	// cached copy answers, with #1's own link.
	shared, err := review.Diff(ctx, alice, api1)
	if err != nil || tokens.calls != 1 || shared.Patch != got.Patch {
		t.Errorf("Diff(#1) between the same commits: error = %v after %d calls, want the cached text", err, tokens.calls)
	}
	if shared.URL != "https://github.com/acme/api/pull/1/files" || got.URL != "https://github.com/acme/api/pull/2/files" {
		t.Errorf("the links are %s and %s, want each pull request's own", shared.URL, got.URL)
	}
}

func TestDraftsAndViewedFiles(t *testing.T) {
	review, _, _, _ := reviewOf(t, &pulls{})
	ctx, alice := t.Context(), &principal{person: true}
	comment := store.DraftComment{ID: "c1", Path: "a.go", Side: SideRight, Line: 1, Body: "why?"}

	empty, err := review.Draft(ctx, alice, api1, headSHA)
	if err != nil || !empty.Empty() || len(empty.Viewed) != 0 || empty.HeadSHA != headSHA {
		t.Fatalf("Draft() before anything = %+v, %v, want an empty draft", empty, err)
	}
	if _, err := review.SaveDraft(ctx, alice, api1, headSHA, "looks good", []store.DraftComment{comment}); err != nil {
		t.Fatalf("SaveDraft() error = %v", err)
	}
	if got, err := review.SetViewed(ctx, alice, api1, headSHA, "a.go", true); err != nil || len(got) != 1 {
		t.Fatalf("SetViewed() error = %v", err)
	}
	got, err := review.Draft(ctx, alice, api1, headSHA)
	if err != nil || got.Body != "looks good" || len(got.Comments) != 1 || got.Comments[0] != comment {
		t.Errorf("Draft() = %+v, %v, want what was saved", got, err)
	}
	if len(got.Viewed) != 1 || got.Viewed[0] != "a.go" || !got.UpdatedAt.Equal(now) {
		t.Errorf("Draft() viewed %v at %s, want [a.go] at %s", got.Viewed, got.UpdatedAt, now)
	}
	other, err := review.Draft(ctx, alice, api1, "feedface")
	if err != nil || !other.Empty() || len(other.Viewed) != 0 {
		t.Errorf("Draft() at another head = %+v, %v, want nothing: a draft belongs to one commit", other, err)
	}
	if _, err := review.SetViewed(ctx, alice, api1, headSHA, "a.go", false); err != nil {
		t.Fatalf("SetViewed(false) error = %v", err)
	}
	cleared, err := review.SaveDraft(ctx, alice, api1, headSHA, "", nil)
	if err != nil || !cleared.Empty() || len(cleared.Viewed) != 0 {
		t.Errorf("SaveDraft() of nothing = %+v, %v, want an empty draft", cleared, err)
	}

	hidden, _, _, _ := reviewOf(t, &pulls{hidden: true})
	if _, err := hidden.SaveDraft(ctx, alice, api1, headSHA, "x", nil); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("SaveDraft() on a pull request out of sight: error = %v, want ErrNotFound", err)
	}
	if _, err := hidden.SetViewed(ctx, alice, api1, headSHA, "a.go", true); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("SetViewed() on a pull request out of sight: error = %v, want ErrNotFound", err)
	}
}

func TestDraftInputIsChecked(t *testing.T) {
	review, _, _, _ := reviewOf(t, &pulls{})
	ctx, alice := t.Context(), &principal{person: true}
	ok := store.DraftComment{ID: "c1", Path: "a.go", Side: SideRight, Line: 3, Body: "x"}
	with := func(change func(*store.DraftComment)) []store.DraftComment {
		c := ok
		change(&c)
		return []store.DraftComment{c}
	}
	tests := []struct {
		name     string
		head     string
		body     string
		comments []store.DraftComment
	}{
		{name: "head is not a commit id", head: "main"},
		{name: "body too long", head: headSHA, body: strings.Repeat("x", MaxBodyLen+1)},
		{name: "no id", head: headSHA, comments: with(func(c *store.DraftComment) { c.ID = "" })},
		{name: "duplicate id", head: headSHA, comments: []store.DraftComment{ok, ok}},
		{name: "no path", head: headSHA, comments: with(func(c *store.DraftComment) { c.Path = "" })},
		{name: "bad side", head: headSHA, comments: with(func(c *store.DraftComment) { c.Side = "MIDDLE" })},
		{name: "no line", head: headSHA, comments: with(func(c *store.DraftComment) { c.Line = 0 })},
		{name: "half a range", head: headSHA, comments: with(func(c *store.DraftComment) { c.StartLine = 1 })},
		{name: "too many", head: headSHA, comments: make([]store.DraftComment, MaxDraftComments+1)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := review.SaveDraft(ctx, alice, api1, tt.head, tt.body, tt.comments); !errors.Is(err, ErrInvalid) {
				t.Errorf("SaveDraft() error = %v, want ErrInvalid", err)
			}
		})
	}
	ranged := with(func(c *store.DraftComment) { c.StartLine, c.StartSide = 1, SideRight })
	if _, err := review.SaveDraft(ctx, alice, api1, headSHA, "", ranged); err != nil {
		t.Errorf("SaveDraft() of a range: error = %v", err)
	}
	if _, err := review.SetViewed(ctx, alice, api1, headSHA, "", true); !errors.Is(err, ErrInvalid) {
		t.Errorf("SetViewed() of no path: error = %v, want ErrInvalid", err)
	}
}

func TestDiffCacheEvicts(t *testing.T) {
	c := newDiffCache()
	big := strings.Repeat("x", diffCacheBytes/2)
	for i, sha := range []string{"a", "b", "c"} {
		c.put(diffKey{repoID: 1, baseSHA: "0", headSHA: sha}, &Diff{Patch: big}, now.Add(time.Duration(i)*time.Second))
	}
	if _, ok := c.get(diffKey{repoID: 1, baseSHA: "0", headSHA: "a"}, now); ok {
		t.Error("the oldest diff is still cached past the size limit")
	}
	if _, ok := c.get(diffKey{repoID: 1, baseSHA: "0", headSHA: "c"}, now); !ok {
		t.Error("the newest diff is not cached")
	}
	if c.bytes != 2*len(big) {
		t.Errorf("the cache counts %d bytes, want %d", c.bytes, 2*len(big))
	}
}
