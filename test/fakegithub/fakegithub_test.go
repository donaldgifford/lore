package fakegithub_test

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/time/rate"

	"github.com/donaldgifford/lore/internal/platform/github"
	"github.com/donaldgifford/lore/test/fakegithub"
)

var (
	alice = fakegithub.User{ID: 101, Login: "alice", Name: "Alice A"}
	bob   = fakegithub.User{ID: 102, Login: "bob"}
	bot   = fakegithub.User{ID: 103, Login: "ci[bot]"}

	t0 = time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)

	readPerms = map[string]string{"metadata": "read", "pull_requests": "read"}
)

// at returns t0 plus a number of hours.
func at(hours int) time.Time { return t0.Add(time.Duration(hours) * time.Hour) }

// newFake is a fake with two installations: 1 on the organisation acme,
// with the repositories acme/api (10) and acme/web (11), and 2 on the
// user octo, with octo/dotfiles (20).
func newFake(t *testing.T) *fakegithub.Server {
	t.Helper()
	fake := fakegithub.New(t)
	fake.SetInstallations(
		fakegithub.Installation{ID: 1, Account: "acme", AccountID: 1000},
		fakegithub.Installation{
			ID: 2, Account: "octo", AccountID: 2000, AccountType: fakegithub.TypeUser, RepositorySelection: fakegithub.SelectionSelected,
		},
	)
	fake.SetRepos(
		fakegithub.Repo{ID: 10, Owner: "acme", OwnerID: 1000, Name: "api", Private: true, DefaultBranch: "main", InstallationID: 1},
		fakegithub.Repo{ID: 11, Owner: "acme", OwnerID: 1000, Name: "web", Fork: true, DefaultBranch: "trunk", InstallationID: 1},
		fakegithub.Repo{
			ID: 20, Owner: "octo", OwnerID: 2000, OwnerType: fakegithub.TypeUser, Name: "dotfiles",
			Archived: true, DefaultBranch: "main", InstallationID: 2,
		},
	)
	return fake
}

func appClient(t *testing.T, fake *fakegithub.Server, appID int64) *github.AppClient {
	t.Helper()
	c, err := github.NewAppClient(appID, fake.PEM, fake.BaseURL(), github.WithAppRateLimit(rate.Inf, 1))
	if err != nil {
		t.Fatalf("NewAppClient() error = %v", err)
	}
	return c
}

// mint mints a read-only token for an installation through lore's client.
func mint(t *testing.T, fake *fakegithub.Server, installationID int64) string {
	t.Helper()
	tok, _, err := appClient(t, fake, 1).Mint(t.Context(), installationID, readPerms, nil)
	if err != nil {
		t.Fatalf("Mint(%d) error = %v", installationID, err)
	}
	return tok
}

// answer is one HTTP answer of the fake.
type answer struct {
	status int
	header http.Header
	body   []byte
}

// call sends one request to an absolute URL with a bearer token and, when
// body is not nil, a JSON body.
func call(t *testing.T, method, url, token string, body any) answer {
	t.Helper()
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("marshal request body: %v", err)
		}
		reader = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(t.Context(), method, url, reader)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, url, err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("%s %s: read body: %v", method, url, err)
	}
	return answer{status: resp.StatusCode, header: resp.Header, body: raw}
}

// rest reads a REST path the way go-github does for a GitHub Enterprise
// base URL.
func rest(t *testing.T, fake *fakegithub.Server, path, token string) answer {
	t.Helper()
	return call(t, http.MethodGet, fake.URL+"/api/v3"+path, token, nil)
}

// query posts one GraphQL query.
func query(t *testing.T, fake *fakegithub.Server, token, document string, vars map[string]any) answer {
	t.Helper()
	return call(t, http.MethodPost, fake.URL+"/api/graphql", token, map[string]any{"query": document, "variables": vars})
}

// decode parses JSON keeping numbers exact.
func decode(t *testing.T, raw []byte) any {
	t.Helper()
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		t.Fatalf("decode %s: %v", raw, err)
	}
	return v
}

// roundTrip is a payload as its receiver decodes it.
func roundTrip(t *testing.T, payload any) any {
	t.Helper()
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("marshal payload: %v", err)
	}
	return decode(t, raw)
}

// dig walks a decoded JSON value by object keys and array indexes.
func dig(t *testing.T, v any, path ...any) any {
	t.Helper()
	for _, step := range path {
		switch key := step.(type) {
		case string:
			obj, ok := v.(map[string]any)
			if !ok {
				t.Fatalf("at %v of %v: %T is not an object", step, path, v)
			}
			next, ok := obj[key]
			if !ok {
				t.Fatalf("at %v of %v: no such key in %v", step, path, slices.Sorted(maps.Keys(obj)))
			}
			v = next
		case int:
			list, ok := v.([]any)
			if !ok || key >= len(list) {
				t.Fatalf("at %v of %v: %v has no such element", step, path, v)
			}
			v = list[key]
		default:
			t.Fatalf("dig: step %v is neither a key nor an index", step)
		}
	}
	return v
}

// text is the value at a path, printed: "<nil>" for null.
func text(t *testing.T, v any, path ...any) string {
	t.Helper()
	return fmt.Sprint(dig(t, v, path...))
}

// list is the array at a path.
func list(t *testing.T, v any, path ...any) []any {
	t.Helper()
	out, ok := dig(t, v, path...).([]any)
	if !ok {
		t.Fatalf("at %v: not an array", path)
	}
	return out
}

// keys are the sorted keys of the object at a path.
func keys(t *testing.T, v any, path ...any) []string {
	t.Helper()
	obj, ok := dig(t, v, path...).(map[string]any)
	if !ok {
		t.Fatalf("at %v: not an object", path)
	}
	return slices.Sorted(maps.Keys(obj))
}

// check compares printed values at paths of one document.
func check(t *testing.T, doc any, want map[string]string) {
	t.Helper()
	for path, w := range want {
		steps := make([]any, 0, strings.Count(path, ".")+1)
		for part := range strings.SplitSeq(path, ".") {
			var index int
			if _, err := fmt.Sscanf(part, "#%d", &index); err == nil {
				steps = append(steps, index)
				continue
			}
			steps = append(steps, part)
		}
		if got := text(t, doc, steps...); got != w {
			t.Errorf("%s = %q, want %q", path, got, w)
		}
	}
}

var nextLinkRE = regexp.MustCompile(`<([^>]+)>; rel="next"`)

// nextLink is the URL of the Link header's next page, or "".
func nextLink(a answer) string {
	m := nextLinkRE.FindStringSubmatch(a.header.Get("Link"))
	if m == nil {
		return ""
	}
	return m[1]
}

// thread is a pull request on acme/api with every kind of entry.
func thread() fakegithub.PR {
	closed := at(5)
	return fakegithub.PR{
		RepoID: 10, Number: 7, NodeID: "PR_seven", DatabaseID: 7007, Title: "Add the thing", Body: "It adds the thing.",
		State: fakegithub.StateMerged, Locked: true, Author: alice, MergedBy: &bob,
		BaseRef: "main", BaseSHA: "base000", HeadRef: "feature", HeadSHA: "head111", HeadCommittedAt: at(1),
		CreatedAt: at(0), UpdatedAt: at(5), ClosedAt: &closed, MergedAt: &closed,
		Additions: 12, Deletions: 3, Mergeable: fakegithub.MergeableYes, ReviewDecision: "APPROVED", ChecksState: "SUCCESS",
		Labels:         []fakegithub.Label{{Name: "bug", Color: "d73a4a", Description: "Something is broken"}, {Name: "p1", Color: "ffffff"}},
		Assignees:      []fakegithub.User{alice},
		RequestedUsers: []fakegithub.User{bob},
		RequestedTeams: []fakegithub.Team{{ID: 900, Org: "acme", Slug: "backend", Name: "Backend"}},
		Files: []fakegithub.File{
			{Path: "a.go", Status: "ADDED", Additions: 5},
			{Path: "b.go", Status: "MODIFIED", Additions: 4, Deletions: 1},
			{Path: "c.go", Status: "DELETED", Deletions: 2},
			{Path: "e.go", Status: "RENAMED", PreviousPath: "d.go", Additions: 2},
			{Path: "f.go", Status: "MODIFIED", Additions: 1},
		},
		Reviews: []fakegithub.Review{
			{ID: 501, Author: bob, State: fakegithub.ReviewChangesRequested, Body: "No.", CommitSHA: "head000", SubmittedAt: at(1)},
			{ID: 502, Author: bot, State: fakegithub.ReviewCommented, Body: "Lint is clean.", CommitSHA: "head111", SubmittedAt: at(2)},
			{ID: 503, Author: bob, State: fakegithub.ReviewApproved, Body: "Yes.", CommitSHA: "head111", SubmittedAt: at(3)},
			{ID: 504, Author: alice, State: fakegithub.ReviewPending, Body: "Draft."},
		},
		Comments: []fakegithub.Comment{
			{ID: 601, Author: bob, Body: "First.", CreatedAt: at(1), UpdatedAt: at(1)},
			{ID: 602, Author: alice, Body: "Second.", CreatedAt: at(2), UpdatedAt: at(3)},
			{ID: 603, Author: bot, Body: "Third.", CreatedAt: at(4), UpdatedAt: at(4)},
		},
		ReviewComments: []fakegithub.ReviewComment{
			{
				ID: 701, ReviewID: 501, Author: bob, Body: "Why?", Path: "a.go", Side: "RIGHT", DiffHunk: "@@ -0,0 +1 @@",
				CommitSHA: "head000", Line: 3, OriginalLine: 3, CreatedAt: at(1), UpdatedAt: at(1),
			},
			{
				ID: 702, ReviewID: 501, InReplyToID: 701, Author: alice, Body: "Because.", Path: "a.go", Side: "RIGHT",
				CommitSHA: "head000", Line: 3, OriginalLine: 3, CreatedAt: at(2), UpdatedAt: at(2),
			},
			{
				ID: 703, ReviewID: 503, Author: bob, Body: "These lines.", Path: "b.go", Side: "RIGHT", StartSide: "RIGHT",
				CommitSHA: "head111", Line: 9, StartLine: 7, OriginalLine: 9, CreatedAt: at(3), UpdatedAt: at(3),
			},
		},
	}
}

func TestMintAndListRepositories(t *testing.T) {
	t.Parallel()
	fake := newFake(t)
	app := appClient(t, fake, 1)

	installs, err := app.ListInstallations(t.Context())
	if err != nil {
		t.Fatalf("ListInstallations() error = %v", err)
	}
	want := []github.Installation{
		{ID: 1, Account: "acme", AccountID: 1000, AccountType: "Organization", RepositorySelection: "all"},
		{ID: 2, Account: "octo", AccountID: 2000, AccountType: "User", RepositorySelection: "selected"},
	}
	if !slices.Equal(installs, want) {
		t.Errorf("ListInstallations() = %+v, want %+v", installs, want)
	}

	tok, expires, err := app.Mint(t.Context(), 1, readPerms, nil)
	if err != nil {
		t.Fatalf("Mint() error = %v", err)
	}
	if until := time.Until(expires); until < 50*time.Minute || until > 70*time.Minute {
		t.Errorf("Mint() expires in %v, want about an hour", until)
	}
	mints := fake.Mints()
	if len(mints) != 1 || mints[0].InstallationID != 1 || mints[0].Token != tok || !maps.Equal(mints[0].Permissions, readPerms) {
		t.Errorf("Mints() = %+v, want one for installation 1 with %v", mints, readPerms)
	}

	// The lore App holds contents:read, so asking to write is refused.
	if _, _, err := app.Mint(t.Context(), 1, map[string]string{"contents": "write"}, nil); !errors.Is(err, github.ErrTokenPermissions) {
		t.Errorf("Mint(contents:write) error = %v, want ErrTokenPermissions", err)
	}
	// Members is an organisation's permission: the installation on acme
	// has it and the one on the user octo does not.
	members := map[string]string{"metadata": "read", "members": "read"}
	if _, _, err := app.Mint(t.Context(), 1, members, nil); err != nil {
		t.Errorf("Mint(members:read) on an organisation: error = %v", err)
	}
	if _, _, err := app.Mint(t.Context(), 2, members, nil); !errors.Is(err, github.ErrTokenPermissions) {
		t.Errorf("Mint(members:read) on a personal account: error = %v, want ErrTokenPermissions", err)
	}
	if _, _, err := app.Mint(t.Context(), 99, readPerms, nil); !errors.Is(err, github.ErrInstallationGone) {
		t.Errorf("Mint(unknown installation) error = %v, want ErrInstallationGone", err)
	}

	first := rest(t, fake, "/installation/repositories?per_page=1", tok)
	if first.status != http.StatusOK {
		t.Fatalf("first page status = %d, body %s", first.status, first.body)
	}
	check(t, decode(t, first.body), map[string]string{
		"total_count":                    "2",
		"repositories.#0.id":             "10",
		"repositories.#0.name":           "api",
		"repositories.#0.full_name":      "acme/api",
		"repositories.#0.private":        "true",
		"repositories.#0.archived":       "false",
		"repositories.#0.fork":           "false",
		"repositories.#0.default_branch": "main",
		"repositories.#0.owner.login":    "acme",
		"repositories.#0.owner.id":       "1000",
		"repositories.#0.owner.type":     "Organization",
	})
	next := nextLink(first)
	if next == "" {
		t.Fatalf("first page has no next link: Link = %q", first.header.Get("Link"))
	}
	second := call(t, http.MethodGet, next, tok, nil)
	doc := decode(t, second.body)
	if got := len(list(t, doc, "repositories")); got != 1 {
		t.Fatalf("second page has %d repositories, want 1", got)
	}
	check(t, doc, map[string]string{"repositories.#0.full_name": "acme/web", "repositories.#0.fork": "true"})
	if nextLink(second) != "" {
		t.Errorf("second page links a next page: %q", second.header.Get("Link"))
	}

	// The other installation's token sees only its own repository.
	other := rest(t, fake, "/installation/repositories", mint(t, fake, 2))
	check(t, decode(t, other.body), map[string]string{
		"total_count": "1", "repositories.#0.full_name": "octo/dotfiles", "repositories.#0.owner.type": "User",
		"repositories.#0.archived": "true",
	})
}

func TestTokens(t *testing.T) {
	t.Parallel()
	fake := newFake(t)
	app := appClient(t, fake, 1)
	tok := mint(t, fake, 1)
	const path = "/installation/repositories"

	for name, token := range map[string]string{"missing": "", "unknown": "ghs_nope"} {
		if got := rest(t, fake, path, token).status; got != http.StatusUnauthorized {
			t.Errorf("%s token: status = %d, want 401", name, got)
		}
	}

	fake.SetRate("graphql", fakegithub.Rate{Limit: 5000, Remaining: 1234, Reset: at(1)})
	client, err := github.NewClient(tok, fake.BaseURL(), github.WithRateLimit(rate.Inf, 1))
	if err != nil {
		t.Fatalf("NewClient() error = %v", err)
	}
	readings, err := client.ReadRateLimit(t.Context())
	if err != nil {
		t.Fatalf("ReadRateLimit() error = %v", err)
	}
	if got, want := readings.Resources[github.ResourceGraphQL], (github.Reading{Limit: 5000, Remaining: 1234, Reset: at(1)}); got != want {
		t.Errorf("graphql reading = %+v, want %+v", got, want)
	}
	if got := readings.Resources[github.ResourceCore].Remaining; got != 5000 {
		t.Errorf("core remaining = %d, want 5000", got)
	}

	if err := app.Revoke(t.Context(), tok); err != nil {
		t.Fatalf("Revoke() error = %v", err)
	}
	if got := fake.Revokes(); !slices.Equal(got, []string{tok}) {
		t.Errorf("Revokes() = %v, want [%s]", got, tok)
	}
	if got := rest(t, fake, path, tok).status; got != http.StatusUnauthorized {
		t.Errorf("revoked token: status = %d, want 401", got)
	}

	// A deleted installation's tokens stop working too.
	tok = mint(t, fake, 2)
	fake.DeleteInstallation(2)
	if got := rest(t, fake, path, tok).status; got != http.StatusUnauthorized {
		t.Errorf("deleted installation's token: status = %d, want 401", got)
	}

	// An App the fake does not serve is refused, not shown the default
	// App's installations.
	if _, err := appClient(t, fake, 42).ListInstallations(t.Context()); !errors.Is(err, github.ErrUnauthorized) {
		t.Errorf("ListInstallations() as an unknown App: error = %v, want ErrUnauthorized", err)
	}
}

func TestInjection(t *testing.T) {
	t.Parallel()
	fake := newFake(t)
	tok := mint(t, fake, 1)
	const path = "/installation/repositories?per_page=1"

	// A secondary limit answers the next request in its scope, once.
	fake.SetSecondaryLimit(fakegithub.SecondaryRepos, 1, 2*time.Second)
	limited := rest(t, fake, path, tok)
	if limited.status != http.StatusForbidden || limited.header.Get("Retry-After") != "2" {
		t.Errorf("secondary limit = %d with Retry-After %q, want 403 with 2", limited.status, limited.header.Get("Retry-After"))
	}
	check(t, decode(t, limited.body), map[string]string{
		"message": fakegithub.SecondaryLimitMessage, "documentation_url": fakegithub.SecondaryLimitDocURL,
	})

	// A failing page answers 502 as often as asked, then serves.
	fake.FailPage(2, 1)
	for _, step := range []struct {
		page string
		want int
	}{{"1", http.StatusOK}, {"2", http.StatusBadGateway}, {"2", http.StatusOK}} {
		if got := rest(t, fake, path+"&page="+step.page, tok).status; got != step.want {
			t.Errorf("page %s: status = %d, want %d", step.page, got, step.want)
		}
	}
	if got, want := fake.PageRequests(), []int{1, 1, 2, 2}; !slices.Equal(got, want) {
		t.Errorf("PageRequests() = %v, want %v", got, want)
	}

	// One installation's budget can differ from the others'.
	fake.SetInstallationRate(2, "core", fakegithub.Rate{Limit: 5000, Remaining: 7, Reset: at(1)})
	for installation, want := range map[int64]string{1: "5000", 2: "7"} {
		doc := decode(t, rest(t, fake, "/rate_limit", mint(t, fake, installation)).body)
		check(t, doc, map[string]string{"resources.core.remaining": want, "resources.graphql.remaining": "5000"})
	}
	if got := fake.RateReads(); got != 2 {
		t.Errorf("RateReads() = %d, want 2", got)
	}
	// Every answer to a token says what is left, as GitHub's do.
	fake.SetRate("graphql", fakegithub.Rate{Limit: 5000, Remaining: 4000, Reset: at(2)})
	for name, a := range map[string]answer{
		"core":    rest(t, fake, path, mint(t, fake, 2)),
		"graphql": query(t, fake, tok, threadQuery, map[string]any{"owner": "acme", "name": "api", "number": 1}),
	} {
		want := map[string]string{
			"core":    "5000 7 4993 " + fmt.Sprint(at(1).Unix()) + " core",
			"graphql": "5000 4000 1000 " + fmt.Sprint(at(2).Unix()) + " graphql",
		}[name]
		h := a.header
		got := strings.Join([]string{
			h.Get("X-RateLimit-Limit"), h.Get("X-RateLimit-Remaining"), h.Get("X-RateLimit-Used"),
			h.Get("X-RateLimit-Reset"), h.Get("X-RateLimit-Resource"),
		}, " ")
		if got != want {
			t.Errorf("%s rate headers = %q, want %q", name, got, want)
		}
	}

	// A token restricted to one repository lists only that one, and a
	// repository of another installation cannot be asked for.
	app := appClient(t, fake, 1)
	scoped, _, err := app.Mint(t.Context(), 1, readPerms, []int64{11})
	if err != nil {
		t.Fatalf("Mint(repository 11) error = %v", err)
	}
	check(t, decode(t, rest(t, fake, "/installation/repositories", scoped).body), map[string]string{
		"total_count": "1", "repositories.#0.full_name": "acme/web",
	})
	if _, _, err := app.Mint(t.Context(), 1, readPerms, []int64{20}); !errors.Is(err, github.ErrTokenPermissions) {
		t.Errorf("Mint(another installation's repository) error = %v, want the 422 lore reads as ErrTokenPermissions", err)
	}

	// A failing revoke leaves the token working.
	fake.SetRevokeStatus(http.StatusInternalServerError)
	if err := app.Revoke(t.Context(), tok); !errors.Is(err, github.ErrTransient) {
		t.Errorf("Revoke() with a failing endpoint: error = %v, want ErrTransient", err)
	}
	if got := rest(t, fake, path, tok).status; got != http.StatusOK {
		t.Errorf("after a failed revoke: status = %d, want 200", got)
	}

	// A suspended installation is listed and mints nothing.
	suspended := at(-24)
	fake.SetInstallations(fakegithub.Installation{ID: 1, Account: "acme", AccountID: 1000, SuspendedAt: &suspended})
	installs, err := app.ListInstallations(t.Context())
	if err != nil || len(installs) != 1 || !installs[0].SuspendedAt.Equal(suspended) {
		t.Errorf("ListInstallations() = %+v, error %v, want one suspended at %v", installs, err, suspended)
	}
	if _, _, err := app.Mint(t.Context(), 1, readPerms, nil); !errors.Is(err, github.ErrForbidden) {
		t.Errorf("Mint(suspended installation) error = %v, want ErrForbidden", err)
	}
}

func TestRESTListings(t *testing.T) {
	t.Parallel()
	fake := newFake(t)
	fake.SetPulls(thread())
	fake.SetTeams(
		fakegithub.Team{ID: 900, Org: "acme", Slug: "backend", Name: "Backend", Members: []fakegithub.User{alice, bob, bot}},
		fakegithub.Team{ID: 901, Org: "acme", Slug: "frontend", Name: "Frontend"},
		fakegithub.Team{ID: 902, Org: "acme", Slug: "ops", Name: "Ops"},
	)
	tok := mint(t, fake, 1)

	tests := []struct {
		name string
		path string
		// wantKeys are the keys of an entry and wantIDs the ids of the
		// three entries, in order.
		wantKeys []string
		wantIDs  []string
		// first are values of the first entry.
		first map[string]string
	}{
		{
			name:     "issue comments",
			path:     "/repos/acme/api/issues/7/comments",
			wantKeys: []string{"body", "created_at", "id", "node_id", "updated_at", "user"},
			wantIDs:  []string{"601", "602", "603"},
			first: map[string]string{
				"node_id": "IC_601", "user.login": "bob", "user.id": "102", "user.type": "User", "body": "First.",
				"created_at": "2026-03-01T13:00:00Z", "updated_at": "2026-03-01T13:00:00Z",
			},
		},
		{
			// The pending review, 504, is its author's alone.
			name:     "reviews",
			path:     "/repos/acme/api/pulls/7/reviews",
			wantKeys: []string{"body", "commit_id", "id", "node_id", "state", "submitted_at", "user"},
			wantIDs:  []string{"501", "502", "503"},
			first: map[string]string{
				"node_id": "PRR_501", "user.login": "bob", "state": "CHANGES_REQUESTED", "body": "No.",
				"commit_id": "head000", "submitted_at": "2026-03-01T13:00:00Z",
			},
		},
		{
			name: "review comments",
			path: "/repos/acme/api/pulls/7/comments",
			wantKeys: []string{
				"body", "commit_id", "created_at", "diff_hunk", "id", "line", "node_id", "original_line", "path",
				"pull_request_review_id", "side", "start_line", "start_side", "updated_at", "user",
			},
			wantIDs: []string{"701", "702", "703"},
			first: map[string]string{
				"node_id": "PRRC_701", "pull_request_review_id": "501", "user.login": "bob", "body": "Why?", "path": "a.go",
				"side": "RIGHT", "start_side": "<nil>", "line": "3", "start_line": "<nil>", "original_line": "3",
				"diff_hunk": "@@ -0,0 +1 @@", "commit_id": "head000", "created_at": "2026-03-01T13:00:00Z",
			},
		},
		{
			name:     "teams",
			path:     "/orgs/acme/teams",
			wantKeys: []string{"id", "name", "slug"},
			wantIDs:  []string{"900", "901", "902"},
			first:    map[string]string{"slug": "backend", "name": "Backend"},
		},
		{
			name:     "team members",
			path:     "/orgs/acme/teams/backend/members",
			wantKeys: []string{"avatar_url", "id", "login", "type"},
			wantIDs:  []string{"101", "102", "103"},
			first:    map[string]string{"login": "alice", "type": "User"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			first := rest(t, fake, tt.path+"?per_page=2", tok)
			if first.status != http.StatusOK {
				t.Fatalf("status = %d, body %s", first.status, first.body)
			}
			page := list(t, decode(t, first.body))
			if len(page) != 2 {
				t.Fatalf("first page has %d entries, want 2", len(page))
			}
			if got := keys(t, page[0]); !slices.Equal(got, tt.wantKeys) {
				t.Errorf("keys = %v, want %v", got, tt.wantKeys)
			}
			check(t, page[0], tt.first)

			next := nextLink(first)
			if next == "" {
				t.Fatalf("first page has no next link: Link = %q", first.header.Get("Link"))
			}
			second := call(t, http.MethodGet, next, tok, nil)
			if nextLink(second) != "" {
				t.Errorf("last page links a next page: %q", second.header.Get("Link"))
			}
			page = append(page, list(t, decode(t, second.body))...)
			ids := make([]string, 0, len(page))
			for _, entry := range page {
				ids = append(ids, text(t, entry, "id"))
			}
			if !slices.Equal(ids, tt.wantIDs) {
				t.Errorf("ids = %v, want %v", ids, tt.wantIDs)
			}
		})
	}

	t.Run("reply and range", func(t *testing.T) {
		t.Parallel()
		page := list(t, decode(t, rest(t, fake, "/repos/acme/api/pulls/7/comments", tok).body))
		check(t, page[1], map[string]string{"in_reply_to_id": "701"})
		check(t, page[2], map[string]string{"start_line": "7", "start_side": "RIGHT", "line": "9"})
	})

	t.Run("not found", func(t *testing.T) {
		t.Parallel()
		other := mint(t, fake, 2)
		for name, a := range map[string]answer{
			"another installation's repository": rest(t, fake, "/repos/acme/api/pulls/7/reviews", other),
			"no such pull request":              rest(t, fake, "/repos/acme/api/pulls/8/reviews", tok),
			"no such team":                      rest(t, fake, "/orgs/acme/teams/nope/members", tok),
		} {
			if a.status != http.StatusNotFound {
				t.Errorf("%s: status = %d, want 404", name, a.status)
			}
		}
		empty := rest(t, fake, "/orgs/elsewhere/teams", tok)
		if got := strings.TrimSpace(string(empty.body)); empty.status != http.StatusOK || got != "[]" {
			t.Errorf("teams of an organisation without any = %d %s, want 200 []", empty.status, got)
		}
	})
}

const (
	threadQuery = `query Thread($owner: String!, $name: String!, $number: Int!) {
  repository(owner: $owner, name: $name) { pullRequest(number: $number) { id } }
  rateLimit { cost remaining resetAt }
}`
	threadFilesQuery    = `query ThreadFiles($owner: String!, $name: String!, $number: Int!, $after: String) { repository { id } }`
	pullsQuery          = `query Pulls($owner: String!, $name: String!, $first: Int!, $after: String) { repository { id } }`
	updatedThreadsQuery = `query UpdatedThreads($q: String!, $first: Int!, $after: String) { search(query: $q) { issueCount } }`
)

// prNodeKeys are the fields of a pull request node, sorted.
var prNodeKeys = []string{
	"additions", "assignees", "author", "baseRefName", "baseRefOid", "body", "changedFiles", "closedAt", "comments", "commits",
	"createdAt", "deletions", "files", "fullDatabaseId", "headRefName", "headRefOid", "id", "isDraft", "labels", "latestReviews",
	"locked", "mergeable", "mergedAt", "mergedBy", "number", "repository", "reviewDecision", "reviewRequests", "reviews", "state",
	"title", "totalCommentsCount", "updatedAt",
}

func TestGraphQLThread(t *testing.T) {
	t.Parallel()
	fake := newFake(t)
	fake.SetPulls(thread(), fakegithub.PR{RepoID: 10, Number: 8, Author: bot, CreatedAt: at(0), UpdatedAt: at(0)})
	fake.SetRate("graphql", fakegithub.Rate{Limit: 5000, Remaining: 4321, Reset: at(24)})
	tok := mint(t, fake, 1)

	a := query(t, fake, tok, threadQuery, map[string]any{"owner": "acme", "name": "api", "number": 7})
	if a.status != http.StatusOK {
		t.Fatalf("status = %d, body %s", a.status, a.body)
	}
	doc := decode(t, a.body)
	check(t, doc, map[string]string{
		"data.rateLimit.cost": "1", "data.rateLimit.remaining": "4321", "data.rateLimit.resetAt": "2026-03-02T12:00:00Z",
	})
	pr := dig(t, doc, "data", "repository", "pullRequest")
	if got := keys(t, pr); !slices.Equal(got, prNodeKeys) {
		t.Errorf("pull request fields = %v, want %v", got, prNodeKeys)
	}
	check(t, pr, map[string]string{
		"id": "PR_seven", "fullDatabaseId": "7007", "number": "7", "title": "Add the thing", "body": "It adds the thing.",
		"state": "MERGED", "isDraft": "false", "locked": "true",
		"createdAt": "2026-03-01T12:00:00Z", "updatedAt": "2026-03-01T17:00:00Z",
		"closedAt": "2026-03-01T17:00:00Z", "mergedAt": "2026-03-01T17:00:00Z",
		"author.__typename": "User", "author.login": "alice", "author.databaseId": "101", "author.name": "Alice A",
		"author.avatarUrl":    "https://avatars.githubusercontent.com/u/101?v=4",
		"mergedBy.__typename": "User", "mergedBy.login": "bob", "mergedBy.name": "<nil>",
		"baseRefName": "main", "baseRefOid": "base000", "headRefName": "feature", "headRefOid": "head111",
		"additions": "12", "deletions": "3", "changedFiles": "5", "totalCommentsCount": "6",
		"mergeable": "MERGEABLE", "reviewDecision": "APPROVED",
		"labels.nodes.#0.name": "bug", "labels.nodes.#0.color": "d73a4a", "labels.nodes.#0.description": "Something is broken",
		"labels.nodes.#1.description": "<nil>",
		"assignees.nodes.#0.login":    "alice", "assignees.nodes.#0.databaseId": "101", "assignees.nodes.#0.name": "Alice A",
		"reviewRequests.nodes.#0.requestedReviewer.__typename": "User",
		"reviewRequests.nodes.#0.requestedReviewer.login":      "bob",
		"reviewRequests.nodes.#0.requestedReviewer.databaseId": "102",
		"reviewRequests.nodes.#1.requestedReviewer.__typename": "Team",
		"reviewRequests.nodes.#1.requestedReviewer.slug":       "backend",
		"reviewRequests.nodes.#1.requestedReviewer.databaseId": "900",
		"comments.totalCount":                                  "3",
		"reviews.totalCount":                                   "3",
		"commits.nodes.#0.commit.oid":                          "head111",
		"commits.nodes.#0.commit.committedDate":                "2026-03-01T13:00:00Z",
		"commits.nodes.#0.commit.statusCheckRollup.state":      "SUCCESS",
		"files.nodes.#0.path":                                  "a.go",
		"files.nodes.#0.additions":                             "5",
		"files.nodes.#0.deletions":                             "0",
		"files.nodes.#0.changeType":                            "ADDED",
		"files.pageInfo.hasNextPage":                           "false",
		"repository.databaseId":                                "10",
		"repository.name":                                      "api",
		"repository.owner.login":                               "acme",
	})
	if got := len(list(t, pr, "files", "nodes")); got != 5 {
		t.Errorf("files = %d, want 5", got)
	}

	// The latest review of each author, oldest first: the bot's comment,
	// then bob's approval, which replaced his request for changes. The
	// pending review is left out.
	latest := list(t, pr, "latestReviews", "nodes")
	if len(latest) != 2 {
		t.Fatalf("latestReviews = %d nodes, want 2: %v", len(latest), latest)
	}
	if got, want := keys(
		t,
		latest[0],
	), []string{
		"author",
		"body",
		"commit",
		"fullDatabaseId",
		"id",
		"state",
		"submittedAt",
	}; !slices.Equal(
		got,
		want,
	) {
		t.Errorf("review fields = %v, want %v", got, want)
	}
	check(t, latest[0], map[string]string{"fullDatabaseId": "502", "state": "COMMENTED", "author.__typename": "Bot", "author.login": "ci[bot]"})
	if _, named := latest[0].(map[string]any)["author"].(map[string]any)["name"]; named {
		t.Error("a Bot author has a name field")
	}
	check(t, latest[1], map[string]string{
		"id": "PRR_503", "fullDatabaseId": "503", "state": "APPROVED", "body": "Yes.", "submittedAt": "2026-03-01T15:00:00Z",
		"author.login": "bob", "commit.oid": "head111",
	})

	// A bare pull request: defaults and nulls.
	bare := dig(t, decode(t, query(t, fake, tok, threadQuery, map[string]any{"owner": "ACME", "name": "API", "number": 8}).body),
		"data", "repository", "pullRequest")
	check(t, bare, map[string]string{
		"id": "PR_10000008", "fullDatabaseId": "10000008", "state": "OPEN", "mergeable": "UNKNOWN", "reviewDecision": "<nil>",
		"closedAt": "<nil>", "mergedAt": "<nil>", "mergedBy": "<nil>", "author.__typename": "Bot",
		"commits.nodes.#0.commit.statusCheckRollup": "<nil>", "files.pageInfo.endCursor": "<nil>",
	})

	// No such pull request: null beside the repository, and GitHub's
	// NOT_FOUND error for the pull request's path.
	missing := decode(t, query(t, fake, tok, threadQuery, map[string]any{"owner": "acme", "name": "api", "number": 99}).body)
	check(t, missing, map[string]string{
		"data.repository.pullRequest": "<nil>", "errors.#0.type": "NOT_FOUND", "errors.#0.path.#1": "pullRequest",
	})

	if got := fake.GraphQLCalls(fakegithub.OpThread); got != 3 {
		t.Errorf("GraphQLCalls(Thread) = %d, want 3", got)
	}
}

func TestGraphQLThreadFiles(t *testing.T) {
	t.Parallel()
	fake := newFake(t)
	fake.SetPulls(thread())
	fake.SetFilesPageSize(2)
	tok := mint(t, fake, 1)
	vars := map[string]any{"owner": "acme", "name": "api", "number": 7}

	files := dig(t, decode(t, query(t, fake, tok, threadQuery, vars).body), "data", "repository", "pullRequest", "files")
	var paths []string
	for page := 1; ; page++ {
		for _, node := range list(t, files, "nodes") {
			paths = append(paths, text(t, node, "path")+":"+text(t, node, "changeType"))
		}
		if text(t, files, "pageInfo", "hasNextPage") != "true" {
			if page != 3 {
				t.Errorf("the files ended on page %d, want 3", page)
			}
			break
		}
		vars["after"] = text(t, files, "pageInfo", "endCursor")
		a := query(t, fake, tok, threadFilesQuery, vars)
		if a.status != http.StatusOK {
			t.Fatalf("ThreadFiles status = %d, body %s", a.status, a.body)
		}
		pr := dig(t, decode(t, a.body), "data", "repository", "pullRequest")
		if got := keys(t, pr); !slices.Equal(got, []string{"files"}) {
			t.Fatalf("ThreadFiles pull request fields = %v, want [files]", got)
		}
		files = dig(t, pr, "files")
	}
	want := []string{"a.go:ADDED", "b.go:MODIFIED", "c.go:DELETED", "e.go:RENAMED", "f.go:MODIFIED"}
	if !slices.Equal(paths, want) {
		t.Errorf("files = %v, want %v", paths, want)
	}
	if got := fake.GraphQLCalls(fakegithub.OpThreadFiles); got != 2 {
		t.Errorf("GraphQLCalls(ThreadFiles) = %d, want 2", got)
	}

	vars["after"] = "not-a-cursor"
	bad := decode(t, query(t, fake, tok, threadFilesQuery, vars).body)
	check(t, bad, map[string]string{"errors.#0.type": "INVALID_CURSOR_ARGUMENTS"})
}

func TestGraphQLPulls(t *testing.T) {
	t.Parallel()
	fake := newFake(t)
	for n, updated := range map[int]int{1: 3, 2: 9, 3: 1, 4: 5, 5: 7} {
		fake.PutPull(fakegithub.PR{RepoID: 10, Number: n, Author: alice, CreatedAt: at(0), UpdatedAt: at(updated)})
	}
	fake.PutPull(fakegithub.PR{RepoID: 11, Number: 1, Author: alice, CreatedAt: at(0), UpdatedAt: at(20)})
	tok := mint(t, fake, 1)

	vars := map[string]any{"owner": "acme", "name": "api", "first": 2, "after": nil}
	var numbers []string
	pages := 0
	for {
		pages++
		a := query(t, fake, tok, pullsQuery, vars)
		if a.status != http.StatusOK {
			t.Fatalf("status = %d, body %s", a.status, a.body)
		}
		conn := dig(t, decode(t, a.body), "data", "repository", "pullRequests")
		for _, node := range list(t, conn, "nodes") {
			if got := keys(t, node); !slices.Equal(got, prNodeKeys) {
				t.Fatalf("pull request fields = %v, want %v", got, prNodeKeys)
			}
			numbers = append(numbers, text(t, node, "number"))
		}
		if text(t, conn, "pageInfo", "hasNextPage") != "true" {
			break
		}
		vars["after"] = text(t, conn, "pageInfo", "endCursor")
	}
	// Most recently updated first, two a page.
	if want := []string{"2", "5", "4", "1", "3"}; !slices.Equal(numbers, want) || pages != 3 {
		t.Errorf("pull requests = %v over %d pages, want %v over 3", numbers, pages, want)
	}

	// Pulls filters by state when asked to.
	fake.UpdatePull(10, 4, func(pr *fakegithub.PR) { pr.State = fakegithub.StateMerged })
	fake.UpdatePull(10, 1, func(pr *fakegithub.PR) { pr.State = fakegithub.StateClosed })
	for _, tt := range []struct {
		states []string
		want   []string
	}{
		{states: []string{"OPEN"}, want: []string{"2:OPEN", "5:OPEN", "3:OPEN"}},
		{states: []string{"MERGED", "CLOSED"}, want: []string{"4:MERGED", "1:CLOSED"}},
	} {
		filtered := map[string]any{"owner": "acme", "name": "api", "first": 10, "states": tt.states}
		conn := dig(t, decode(t, query(t, fake, tok, pullsQuery, filtered).body), "data", "repository", "pullRequests")
		got := make([]string, 0, len(tt.want))
		for _, node := range list(t, conn, "nodes") {
			got = append(got, text(t, node, "number")+":"+text(t, node, "state"))
		}
		if !slices.Equal(got, tt.want) {
			t.Errorf("pull requests in %v = %v, want %v", tt.states, got, tt.want)
		}
	}

	// UpdatePull moves a pull request to the front.
	if !fake.UpdatePull(10, 3, func(pr *fakegithub.PR) { pr.UpdatedAt = at(30); pr.Title = "Bumped" }) {
		t.Fatal("UpdatePull(10, 3) found no pull request")
	}
	if fake.UpdatePull(10, 99, func(*fakegithub.PR) { t.Error("UpdatePull called fn for a missing pull request") }) {
		t.Error("UpdatePull(10, 99) reports a pull request")
	}
	vars["after"] = nil
	conn := dig(t, decode(t, query(t, fake, tok, pullsQuery, vars).body), "data", "repository", "pullRequests")
	check(t, conn, map[string]string{"nodes.#0.number": "3", "nodes.#0.title": "Bumped"})
	if pr, ok := fake.Pull(10, 3); !ok || pr.Title != "Bumped" {
		t.Errorf("Pull(10, 3) = %+v, %v, want the bumped pull request", pr, ok)
	}
}

func TestGraphQLUpdatedThreads(t *testing.T) {
	t.Parallel()
	fake := newFake(t)
	// Installation 1 also has a repository of another owner.
	fake.SetRepos(
		fakegithub.Repo{ID: 10, Owner: "acme", Name: "api", InstallationID: 1},
		fakegithub.Repo{ID: 11, Owner: "acme", Name: "web", InstallationID: 1},
		fakegithub.Repo{ID: 12, Owner: "partner", Name: "shared", InstallationID: 1},
		fakegithub.Repo{ID: 20, Owner: "octo", Name: "dotfiles", InstallationID: 2},
	)
	fake.SetPulls(
		fakegithub.PR{RepoID: 10, Number: 1, UpdatedAt: at(1)},
		fakegithub.PR{RepoID: 10, Number: 2, UpdatedAt: at(4)},
		fakegithub.PR{RepoID: 11, Number: 1, UpdatedAt: at(2)},
		fakegithub.PR{RepoID: 11, Number: 2, UpdatedAt: at(2)},
		fakegithub.PR{RepoID: 10, Number: 3, UpdatedAt: at(3)},
		fakegithub.PR{RepoID: 10, Number: 4, UpdatedAt: at(9)},  // after the window
		fakegithub.PR{RepoID: 12, Number: 1, UpdatedAt: at(2)},  // another owner
		fakegithub.PR{RepoID: 20, Number: 1, UpdatedAt: at(2)},  // another installation
		fakegithub.PR{RepoID: 10, Number: 5, UpdatedAt: at(-1)}, // before the window
	)
	// An issue in the window: is:pr leaves it out, is:issue finds only it.
	fake.SetIssues(fakegithub.Issue{RepoID: 11, Number: 9, UpdatedAt: at(3)})
	tok := mint(t, fake, 1)

	// search pages a query to its end and returns the hits, the pages
	// read and the issueCount.
	search := func(t *testing.T, q string, first int) (hits []string, pages int, issueCount string) {
		t.Helper()
		vars := map[string]any{"q": q, "first": first, "after": nil}
		for {
			pages++
			a := query(t, fake, tok, updatedThreadsQuery, vars)
			if a.status != http.StatusOK {
				t.Fatalf("status = %d, body %s", a.status, a.body)
			}
			doc := decode(t, a.body)
			check(t, doc, map[string]string{"data.rateLimit.cost": "1", "data.rateLimit.remaining": "5000"})
			result := dig(t, doc, "data", "search")
			issueCount = text(t, result, "issueCount")
			for _, node := range list(t, result, "nodes") {
				if got, want := keys(t, node), []string{"__typename", "number", "repository", "updatedAt"}; !slices.Equal(got, want) {
					t.Fatalf("search node fields = %v, want %v", got, want)
				}
				hit := fmt.Sprintf("%s/%s#%s@%s", text(t, node, "repository", "owner", "login"),
					text(t, node, "repository", "name"), text(t, node, "number"), text(t, node, "updatedAt"))
				if text(t, node, "__typename") == "Issue" {
					hit += " (issue)"
				}
				hits = append(hits, hit)
			}
			if text(t, result, "pageInfo", "hasNextPage") != "true" {
				return hits, pages, issueCount
			}
			vars["after"] = text(t, result, "pageInfo", "endCursor")
		}
	}

	window := "org:acme is:pr updated:2026-03-01T12:00:00Z..2026-03-01T16:00:00Z sort:updated-asc"
	all := []string{
		"acme/api#1@2026-03-01T13:00:00Z",
		"acme/web#1@2026-03-01T14:00:00Z",
		"acme/web#2@2026-03-01T14:00:00Z",
		"acme/api#3@2026-03-01T15:00:00Z",
		"acme/api#2@2026-03-01T16:00:00Z",
	}

	// Ascending by update, then repository, then number; both ends of the
	// range are included.
	hits, pages, count := search(t, window, 2)
	if !slices.Equal(hits, all) || pages != 3 || count != "5" {
		t.Errorf("search = %v over %d pages with issueCount %s, want %v over 3 pages with 5", hits, pages, count, all)
	}

	// Past the cap the search stops paging, while issueCount stays the
	// true total: the caller has to narrow its window.
	fake.SetSearchCap(3)
	hits, pages, count = search(t, window, 2)
	if !slices.Equal(hits, all[:3]) || pages != 2 || count != "5" {
		t.Errorf("capped search = %v over %d pages with issueCount %s, want %v over 2 pages with 5", hits, pages, count, all[:3])
	}
	fake.SetSearchCap(0)

	open := "is:pr sort:updated-asc updated:>=2026-03-01T16:00:00Z"
	hits, _, count = search(t, open, 100)
	if want := []string{"acme/api#2@2026-03-01T16:00:00Z", "acme/api#4@2026-03-01T21:00:00Z"}; !slices.Equal(hits, want) || count != "2" {
		t.Errorf("open-ended search = %v with issueCount %s, want %v with 2", hits, count, want)
	}

	both := "user:acme updated:2026-03-01T15:00:00Z..2026-03-01T15:00:00Z sort:updated-asc"
	hits, _, _ = search(t, both, 100)
	if want := []string{"acme/api#3@2026-03-01T15:00:00Z", "acme/web#9@2026-03-01T15:00:00Z (issue)"}; !slices.Equal(hits, want) {
		t.Errorf("search of both kinds = %v, want %v", hits, want)
	}
	issues := "is:issue " + both
	hits, _, _ = search(t, issues, 100)
	if want := []string{"acme/web#9@2026-03-01T15:00:00Z (issue)"}; !slices.Equal(hits, want) {
		t.Errorf("is:issue search = %v, want %v", hits, want)
	}

	if got, want := fake.SearchQueries(), []string{window, window, window, window, window, open, both, issues}; !slices.Equal(got, want) {
		t.Errorf("SearchQueries() = %q, want %q", got, want)
	}
	if got := fake.GraphQLCalls(fakegithub.OpUpdatedThreads); got != 8 {
		t.Errorf("GraphQLCalls(UpdatedThreads) = %d, want 8", got)
	}

	// A qualifier the fake would answer wrongly fails loudly.
	bad := query(t, fake, tok, updatedThreadsQuery, map[string]any{"q": "org:acme is:open", "first": 10})
	if bad.status != http.StatusBadRequest || !strings.Contains(string(bad.body), "is:open") {
		t.Errorf("unknown qualifier = %d %s, want 400 naming is:open", bad.status, bad.body)
	}
}

func TestGraphQLRefusals(t *testing.T) {
	t.Parallel()
	fake := newFake(t)
	fake.SetPulls(thread())
	tok := mint(t, fake, 1)
	vars := map[string]any{"owner": "acme", "name": "api", "number": 7}

	unknown := query(t, fake, tok, `query Inbox($login: String!) { viewer { login } }`, map[string]any{"login": "alice"})
	if unknown.status != http.StatusBadRequest || !strings.Contains(string(unknown.body), `\"Inbox\"`) {
		t.Errorf("unknown operation = %d %s, want 400 naming Inbox", unknown.status, unknown.body)
	}
	if got := fake.GraphQLCalls("Inbox"); got != 1 {
		t.Errorf("GraphQLCalls(Inbox) = %d, want 1", got)
	}

	if got := query(t, fake, "", threadQuery, vars).status; got != http.StatusUnauthorized {
		t.Errorf("no token: status = %d, want 401", got)
	}

	// Another installation's repository and a missing one answer alike.
	for name, a := range map[string]answer{
		"another installation's": query(t, fake, mint(t, fake, 2), threadQuery, vars),
		"missing":                query(t, fake, tok, pullsQuery, map[string]any{"owner": "acme", "name": "nope", "first": 10}),
	} {
		if a.status != http.StatusOK {
			t.Errorf("%s repository: status = %d, want 200", name, a.status)
			continue
		}
		check(t, decode(t, a.body), map[string]string{
			"data.repository": "<nil>", "data.rateLimit.cost": "1", "errors.#0.type": "NOT_FOUND", "errors.#0.path.#0": "repository",
		})
	}

	// lore's client reads that answer as ErrNotFound.
	client, err := github.NewClient(tok, fake.BaseURL(), github.WithRateLimit(rate.Inf, 1))
	if err != nil {
		t.Fatalf("NewClient() error = %v", err)
	}
	var out struct {
		Repository *struct{} `json:"repository"`
	}
	err = client.GraphQL(t.Context(), threadQuery, map[string]any{"owner": "acme", "name": "nope", "number": 1}, &out)
	if !errors.Is(err, github.ErrNotFound) || out.Repository != nil {
		t.Errorf("GraphQL(missing repository) = %v with repository %v, want ErrNotFound and nil", err, out.Repository)
	}

	fake.SetSecondaryLimit(fakegithub.SecondaryGraphQL, 1, 3*time.Second)
	err = client.GraphQL(t.Context(), threadQuery, vars, nil)
	if limited, ok := errors.AsType[*github.RateLimitedError](err); !ok || !limited.Secondary || limited.RetryAfter != 3*time.Second {
		t.Errorf("GraphQL under a secondary limit = %v, want a secondary RateLimitedError of 3s", err)
	}
	// The limit answered one request; go-github holds its own client back
	// for the wait, so the next is sent plainly.
	if got := query(t, fake, tok, threadQuery, vars).status; got != http.StatusOK {
		t.Errorf("after the secondary limit: status = %d, want 200", got)
	}
}

// receiver is a webhook endpoint that records what it is sent and answers
// with the next of its statuses, the last one from then on.
type receiver struct {
	*httptest.Server
	mu       sync.Mutex
	statuses []int
	got      []received
}

type received struct {
	header http.Header
	body   []byte
}

func newReceiver(t *testing.T, statuses ...int) *receiver {
	t.Helper()
	rc := &receiver{statuses: statuses}
	rc.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("receiver: read body: %v", err)
		}
		rc.mu.Lock()
		defer rc.mu.Unlock()
		rc.got = append(rc.got, received{header: r.Header.Clone(), body: body})
		status := rc.statuses[0]
		if len(rc.statuses) > 1 {
			rc.statuses = rc.statuses[1:]
		}
		w.WriteHeader(status)
	}))
	t.Cleanup(rc.Close)
	return rc
}

func (rc *receiver) received() []received {
	rc.mu.Lock()
	defer rc.mu.Unlock()
	return slices.Clone(rc.got)
}

// appJWT is a token shaped like an App's JWT. The fake reads its issuer
// and checks no signature.
func appJWT(appID int64) string {
	enc := base64.RawURLEncoding
	claims := fmt.Sprintf(`{"iss":"%d"}`, appID)
	return enc.EncodeToString([]byte(`{"alg":"RS256","typ":"JWT"}`)) + "." + enc.EncodeToString([]byte(claims)) + ".unsigned"
}

// signature is X-Hub-Signature-256, computed apart from the fake.
func signature(secret string, body []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}

func TestDeliverSigns(t *testing.T) {
	t.Parallel()
	fake := newFake(t)
	fake.SetWebhookSecret("s3cret")
	fake.AddApp(fakegithub.App{ID: 7, WebhookSecret: "agent-secret"})
	rc := newReceiver(t, http.StatusAccepted)
	repo := &fakegithub.Repo{ID: 10, Owner: "acme", OwnerID: 1000, Name: "api"}
	pr := thread()
	payload := fakegithub.PullRequestEvent("opened", repo, 1, &pr, alice)

	tests := []struct {
		name       string
		opts       []fakegithub.DeliverOption
		wantSecret string
		wantTarget string
		wantGUID   string
		wantRedo   bool
	}{
		{name: "default app", wantSecret: "s3cret", wantTarget: "1"},
		{name: "another secret", opts: []fakegithub.DeliverOption{fakegithub.WithSecret("wrong")}, wantSecret: "wrong", wantTarget: "1"},
		{name: "another app", opts: []fakegithub.DeliverOption{fakegithub.AsApp(7)}, wantSecret: "agent-secret", wantTarget: "7"},
		{
			name: "given guid", opts: []fakegithub.DeliverOption{fakegithub.WithGUID("11111111-2222-4333-8444-555555555555")},
			wantSecret: "s3cret", wantTarget: "1", wantGUID: "11111111-2222-4333-8444-555555555555",
		},
		{
			name: "same guid again", opts: []fakegithub.DeliverOption{fakegithub.WithGUID("11111111-2222-4333-8444-555555555555")},
			wantSecret: "s3cret", wantTarget: "1", wantGUID: "11111111-2222-4333-8444-555555555555", wantRedo: true,
		},
	}
	// The deliveries are sent in order: the last asserts a redelivery.
	for i, tt := range tests {
		d := fake.Deliver(t, rc.URL, "pull_request", payload, tt.opts...)
		got := rc.received()
		if len(got) != i+1 {
			t.Fatalf("%s: receiver has %d deliveries, want %d", tt.name, len(got), i+1)
		}
		req := got[i]
		if want := signature(tt.wantSecret, req.body); req.header.Get("X-Hub-Signature-256") != want {
			t.Errorf("%s: signature = %q, want %q", tt.name, req.header.Get("X-Hub-Signature-256"), want)
		}
		if fakegithub.Sign(tt.wantSecret, req.body) != signature(tt.wantSecret, req.body) {
			t.Errorf("%s: Sign() differs from HMAC-SHA256", tt.name)
		}
		for header, want := range map[string]string{
			"X-GitHub-Event":                         "pull_request",
			"X-GitHub-Delivery":                      d.GUID,
			"X-GitHub-Hook-Installation-Target-ID":   tt.wantTarget,
			"X-GitHub-Hook-Installation-Target-Type": "integration",
			"Content-Type":                           "application/json",
		} {
			if got := req.header.Get(header); got != want {
				t.Errorf("%s: %s = %q, want %q", tt.name, header, got, want)
			}
		}
		if tt.wantGUID != "" && d.GUID != tt.wantGUID {
			t.Errorf("%s: GUID = %q, want %q", tt.name, d.GUID, tt.wantGUID)
		}
		if d.ID != int64(i+1) || d.StatusCode != http.StatusAccepted || d.Event != "pull_request" || d.Action != "opened" ||
			d.InstallationID != 1 || d.RepositoryID != 10 || d.Redelivery != tt.wantRedo {
			t.Errorf("%s: delivery = %+v", tt.name, d)
		}
		check(t, decode(t, req.body), map[string]string{"action": "opened", "pull_request.number": "7"})
	}

	// A receiver that is down is recorded as never answering.
	rc.Close()
	if d := fake.Deliver(t, rc.URL, "ping", fakegithub.Ping(1)); d.StatusCode != 0 {
		t.Errorf("delivery to a closed receiver: status = %d, want 0", d.StatusCode)
	}

	// lore's client lists the default App's attempts, newest first, and
	// App 7 its own.
	page, next, err := appClient(t, fake, 1).ListHookDeliveries(t.Context(), "", 3)
	if err != nil {
		t.Fatalf("ListHookDeliveries() error = %v", err)
	}
	ids := make([]int64, 0, len(page))
	for i := range page {
		ids = append(ids, page[i].ID)
	}
	if !slices.Equal(ids, []int64{6, 5, 4}) || next != "4" {
		t.Errorf("ListHookDeliveries() = ids %v and cursor %q, want [6 5 4] and 4", ids, next)
	}
	if page[0].OK() || page[0].StatusCode != 0 || page[0].Event != "ping" || !page[1].Redelivery || page[1].RepositoryID != 10 {
		t.Errorf("ListHookDeliveries() = %+v", page)
	}
	page, next, err = appClient(t, fake, 1).ListHookDeliveries(t.Context(), next, 3)
	if err != nil || len(page) != 2 || page[0].ID != 2 || page[1].ID != 1 || next != "" {
		t.Errorf("ListHookDeliveries(second page) = %+v, cursor %q, error %v, want ids 2 and 1 and no cursor", page, next, err)
	}
	page, _, err = appClient(t, fake, 7).ListHookDeliveries(t.Context(), "", 10)
	if err != nil || len(page) != 1 || page[0].ID != 3 {
		t.Errorf("ListHookDeliveries() as App 7 = %+v, error %v, want delivery 3", page, err)
	}
}

func TestRedeliver(t *testing.T) {
	t.Parallel()
	fake := newFake(t)
	fake.SetWebhookSecret("s3cret")
	app := appClient(t, fake, 1)
	rc := newReceiver(t, http.StatusInternalServerError, http.StatusAccepted)
	repo := &fakegithub.Repo{ID: 10, Owner: "acme", OwnerID: 1000, Name: "api"}
	pr := thread()

	failed := fake.Deliver(t, rc.URL, "issue_comment", fakegithub.IssueCommentEvent("created", repo, 1, &pr, &pr.Comments[0], bob))
	if failed.StatusCode != http.StatusInternalServerError {
		t.Fatalf("first delivery status = %d, want 500", failed.StatusCode)
	}

	// Without a webhook URL the fake cannot redeliver, and says so.
	if err := app.RedeliverHook(t.Context(), failed.ID); err == nil || !strings.Contains(err.Error(), "SetWebhookURL") {
		t.Errorf("RedeliverHook() without a webhook URL: error = %v, want one naming SetWebhookURL", err)
	}
	fake.SetWebhookURL(rc.URL)
	if err := app.RedeliverHook(t.Context(), failed.ID); err != nil {
		t.Fatalf("RedeliverHook() error = %v", err)
	}
	if err := app.RedeliverHook(t.Context(), 999); !errors.Is(err, github.ErrNotFound) {
		t.Errorf("RedeliverHook(unknown) error = %v, want ErrNotFound", err)
	}

	got := rc.received()
	if len(got) != 2 {
		t.Fatalf("receiver has %d deliveries, want 2", len(got))
	}
	first, again := got[0], got[1]
	if !bytes.Equal(first.body, again.body) {
		t.Errorf("redelivered body differs:\n%s\n%s", first.body, again.body)
	}
	if g := again.header.Get("X-GitHub-Delivery"); g != failed.GUID {
		t.Errorf("redelivered GUID = %q, want %q", g, failed.GUID)
	}
	if again.header.Get("X-GitHub-Event") != "issue_comment" || again.header.Get("X-Hub-Signature-256") != signature("s3cret", again.body) {
		t.Errorf("redelivered headers = %v", again.header)
	}

	deliveries := fake.Deliveries()
	if len(deliveries) != 2 {
		t.Fatalf("Deliveries() = %+v, want 2", deliveries)
	}
	if d := deliveries[1]; d.ID != 2 || d.GUID != failed.GUID || !d.Redelivery || d.StatusCode != http.StatusAccepted ||
		d.Event != "issue_comment" || d.Action != "created" || d.RepositoryID != 10 {
		t.Errorf("redelivery = %+v", d)
	}

	// A delivery GitHub never got through is redelivered the same way.
	lost := fake.RecordUndelivered(t, "status", fakegithub.StatusEvent(repo, 1, "head111", bot))
	if lost.StatusCode != 0 || len(rc.received()) != 2 {
		t.Fatalf("RecordUndelivered() = %+v with %d received, want status 0 and nothing sent", lost, len(rc.received()))
	}
	if err := app.RedeliverHook(t.Context(), lost.ID); err != nil {
		t.Fatalf("RedeliverHook(undelivered) error = %v", err)
	}
	got = rc.received()
	if len(got) != 3 || got[2].header.Get("X-GitHub-Delivery") != lost.GUID {
		t.Fatalf("receiver has %d deliveries, want the undelivered one third", len(got))
	}
	check(t, decode(t, got[2].body), map[string]string{"sha": "head111", "installation.id": "1"})

	// The single delivery carries the request GitHub made, to the App's
	// JWT alone.
	const path = "/api/v3/app/hook/deliveries/1"
	if got := call(t, http.MethodGet, fake.URL+path, "", nil).status; got != http.StatusUnauthorized {
		t.Errorf("delivery without a JWT: status = %d, want 401", got)
	}
	one := call(t, http.MethodGet, fake.URL+path, appJWT(1), nil)
	if one.status != http.StatusOK {
		t.Fatalf("delivery: status = %d, body %s", one.status, one.body)
	}
	check(t, decode(t, one.body), map[string]string{
		"id": "1", "guid": failed.GUID, "redelivery": "false", "status_code": "500", "event": "issue_comment", "action": "created",
		"installation_id": "1", "repository_id": "10",
		"request.headers.X-GitHub-Delivery": failed.GUID, "request.payload.comment.id": "601",
	})
	if got := fake.Writes(); len(got) != 0 {
		t.Errorf("Writes() = %v, want none: a redelivery is not a write", got)
	}
}

func TestWritesRefused(t *testing.T) {
	t.Parallel()
	fake := newFake(t)
	fake.SetPulls(thread())
	app := appClient(t, fake, 1)
	tok := mint(t, fake, 1)

	// Reads, and the calls that are not writes.
	rest(t, fake, "/repos/acme/api/pulls/7/reviews", tok)
	query(t, fake, tok, threadQuery, map[string]any{"owner": "acme", "name": "api", "number": 7})
	if got := fake.Writes(); len(got) != 0 {
		t.Fatalf("Writes() after reads = %v, want none", got)
	}

	writes := []struct {
		method, path string
		wantStatus   int
	}{
		{http.MethodPost, "/repos/acme/api/issues/7/comments", http.StatusForbidden},
		{http.MethodPut, "/repos/acme/api/pulls/7/merge", http.StatusForbidden},
		{http.MethodPatch, "/repos/acme/api/pulls/7", http.StatusForbidden},
		{http.MethodDelete, "/repos/acme/api/issues/7/labels/bug", http.StatusForbidden},
		// A repository the token cannot see is refused the same way.
		{http.MethodPost, "/repos/octo/dotfiles/pulls/1/reviews", http.StatusForbidden},
		{http.MethodPost, "/orgs/acme/teams", http.StatusNotFound},
	}
	want := make([]fakegithub.Request, 0, len(writes)+1)
	for _, w := range writes {
		a := call(t, w.method, fake.URL+"/api/v3"+w.path, tok, map[string]any{"body": "hello"})
		if a.status != w.wantStatus {
			t.Errorf("%s %s: status = %d, want %d", w.method, w.path, a.status, w.wantStatus)
		}
		if w.wantStatus == http.StatusForbidden {
			check(t, decode(t, a.body), map[string]string{"message": "Resource not accessible by integration"})
		}
		want = append(want, fakegithub.Request{Method: w.method, Path: w.path})
	}

	// A GraphQL mutation is a write too, and no operation the fake knows.
	mutation := query(t, fake, tok, `mutation AddComment($id: ID!) { addComment(input: {subjectId: $id}) { clientMutationId } }`, nil)
	if mutation.status != http.StatusBadRequest || !strings.Contains(string(mutation.body), "mutation AddComment") {
		t.Errorf("mutation = %d %s, want 400 naming it", mutation.status, mutation.body)
	}
	want = append(want, fakegithub.Request{Method: http.MethodPost, Path: "/graphql"})

	if err := app.Revoke(t.Context(), tok); err != nil {
		t.Fatalf("Revoke() error = %v", err)
	}
	if got := fake.Writes(); !slices.Equal(got, want) {
		t.Errorf("Writes() = %v, want %v", got, want)
	}

	// Requests has everything, in order, by GitHub's own paths.
	requests := fake.Requests()
	wantFirst := []fakegithub.Request{
		{Method: http.MethodPost, Path: "/app/installations/1/access_tokens"},
		{Method: http.MethodGet, Path: "/repos/acme/api/pulls/7/reviews"},
		{Method: http.MethodPost, Path: "/graphql"},
		{Method: http.MethodPost, Path: "/repos/acme/api/issues/7/comments"},
	}
	wantLast := fakegithub.Request{Method: http.MethodDelete, Path: "/installation/token"}
	if len(requests) != 11 || !slices.Equal(requests[:4], wantFirst) || requests[10] != wantLast {
		t.Errorf("Requests() = %v, want 11 starting %v and ending %v", requests, wantFirst, wantLast)
	}
}

func TestPayloads(t *testing.T) {
	t.Parallel()
	repo := &fakegithub.Repo{ID: 10, Owner: "acme", OwnerID: 1000, Name: "api", Private: true, DefaultBranch: "main"}
	pr := thread()
	closedAt := at(3)
	issue := fakegithub.Issue{
		RepoID: 10, Number: 12, Title: "It wobbles", Author: alice, State: fakegithub.StateClosed,
		StateReason: fakegithub.ReasonNotPlanned, CreatedAt: at(1), UpdatedAt: at(3), ClosedAt: &closedAt,
		Labels: []fakegithub.Label{{Name: "bug", Color: "d73a4a"}}, Assignees: []fakegithub.User{bob},
		Comments: []fakegithub.Comment{{ID: 70, Author: bob, Body: "Seen.", CreatedAt: at(2), UpdatedAt: at(2)}},
	}
	moved := fakegithub.Issue{RepoID: 11, Number: 3, Title: "It wobbles", CreatedAt: at(1), UpdatedAt: at(4)}
	web := &fakegithub.Repo{ID: 11, Owner: "acme", OwnerID: 1000, Name: "web"}
	team := &fakegithub.Team{ID: 900, Org: "acme", Slug: "backend", Name: "Backend"}
	org := fakegithub.User{ID: 1000, Login: "acme", Type: fakegithub.TypeOrganization}
	in := &fakegithub.Installation{ID: 1, Account: "acme", AccountID: 1000}
	// What every payload on a repository carries.
	onRepo := map[string]string{
		"installation.id": "1", "sender.login": "bob", "sender.id": "102", "sender.type": "User",
		"repository.id": "10", "repository.name": "api", "repository.full_name": "acme/api", "repository.private": "true",
		"repository.owner.login": "acme", "repository.owner.id": "1000", "repository.owner.type": "Organization",
	}
	// What a payload without a repository carries.
	onOrg := map[string]string{"installation.id": "1", "sender.login": "bob", "sender.type": "User"}

	tests := []struct {
		name    string
		payload map[string]any
		common  map[string]string
		want    map[string]string
	}{
		{
			name:    "pull_request closed",
			payload: fakegithub.PullRequestEvent("closed", repo, 1, &pr, bob),
			common:  onRepo,
			want: map[string]string{
				"action": "closed", "number": "7",
				"pull_request.id": "7007", "pull_request.node_id": "PR_seven", "pull_request.number": "7",
				"pull_request.title": "Add the thing", "pull_request.body": "It adds the thing.", "pull_request.state": "closed",
				"pull_request.draft": "false", "pull_request.locked": "true", "pull_request.merged": "true",
				"pull_request.merged_at": "2026-03-01T17:00:00Z", "pull_request.merged_by.login": "bob",
				"pull_request.user.login": "alice", "pull_request.user.id": "101", "pull_request.user.type": "User",
				"pull_request.created_at": "2026-03-01T12:00:00Z", "pull_request.updated_at": "2026-03-01T17:00:00Z",
				"pull_request.closed_at": "2026-03-01T17:00:00Z",
				"pull_request.head.ref":  "feature", "pull_request.head.sha": "head111",
				"pull_request.base.ref": "main", "pull_request.base.sha": "base000",
				"pull_request.labels.#0.name": "bug", "pull_request.labels.#0.color": "d73a4a",
				"pull_request.labels.#0.description": "Something is broken",
				"pull_request.assignees.#0.login":    "alice", "pull_request.requested_reviewers.#0.login": "bob",
				"pull_request.requested_teams.#0.id": "900", "pull_request.requested_teams.#0.slug": "backend",
				"pull_request.requested_teams.#0.name": "Backend",
				"pull_request.additions":               "12", "pull_request.deletions": "3", "pull_request.changed_files": "5",
				"pull_request.comments": "3", "pull_request.review_comments": "3",
			},
		},
		{
			name:    "pull_request labeled",
			payload: fakegithub.PullRequestEvent("labeled", repo, 1, &pr, bob),
			common:  onRepo,
			want:    map[string]string{"label.name": "p1", "label.color": "ffffff", "label.description": "<nil>"},
		},
		{
			name:    "pull_request unlabeled",
			payload: fakegithub.PullRequestEvent("unlabeled", repo, 1, &pr, bob, fakegithub.WithLabel(fakegithub.Label{Name: "wip"})),
			common:  onRepo,
			want:    map[string]string{"label.name": "wip"},
		},
		{
			name:    "pull_request review_requested",
			payload: fakegithub.PullRequestEvent("review_requested", repo, 1, &pr, bob),
			common:  onRepo,
			want:    map[string]string{"requested_reviewer.login": "bob", "requested_reviewer.id": "102"},
		},
		{
			name:    "pull_request review_request_removed of a team",
			payload: fakegithub.PullRequestEvent("review_request_removed", repo, 1, &pr, bob, fakegithub.WithRequestedTeam(team)),
			common:  onRepo,
			want:    map[string]string{"requested_team.id": "900", "requested_team.slug": "backend", "requested_team.name": "Backend"},
		},
		{
			name:    "pull_request synchronize",
			payload: fakegithub.PullRequestEvent("synchronize", repo, 1, &pr, bob, fakegithub.WithBefore("head000")),
			common:  onRepo,
			want:    map[string]string{"before": "head000", "after": "head111"},
		},
		{
			name:    "pull_request assigned",
			payload: fakegithub.PullRequestEvent("assigned", repo, 1, &pr, bob),
			common:  onRepo,
			want:    map[string]string{"assignee.login": "alice", "assignee.id": "101"},
		},
		{
			name:    "pull_request unassigned",
			payload: fakegithub.PullRequestEvent("unassigned", repo, 1, &pr, bob, fakegithub.WithAssignee(bot)),
			common:  onRepo,
			want:    map[string]string{"assignee.login": "ci[bot]", "assignee.type": "Bot"},
		},
		{
			// GitHub sends the pull request with a review, less its merge
			// and sizes: what is there says which it is and how fresh.
			name:    "pull_request_review",
			payload: fakegithub.PullRequestReviewEvent("submitted", repo, 1, &pr, &pr.Reviews[2], bob),
			common:  onRepo,
			want: map[string]string{
				"action": "submitted", "review.id": "503", "review.node_id": "PRR_503", "review.user.login": "bob",
				"review.body": "Yes.", "review.state": "approved", "review.commit_id": "head111",
				"review.submitted_at": "2026-03-01T15:00:00Z",
				"pull_request.id":     "7007", "pull_request.node_id": "PR_seven", "pull_request.number": "7",
				"pull_request.created_at": "2026-03-01T12:00:00Z", "pull_request.updated_at": "2026-03-01T17:00:00Z",
				"pull_request.merged_at": "2026-03-01T17:00:00Z", "pull_request.state": "closed", "pull_request.locked": "true",
				"pull_request.title": "Add the thing", "pull_request.user.login": "alice",
				"pull_request.head.sha": "head111", "pull_request.base.ref": "main", "pull_request.labels.#0.name": "bug",
			},
		},
		{
			name:    "pull_request_review_comment",
			payload: fakegithub.PullRequestReviewCommentEvent("created", repo, 1, &pr, &pr.ReviewComments[1], bob),
			common:  onRepo,
			want: map[string]string{
				"comment.id": "702", "comment.pull_request_review_id": "501", "comment.in_reply_to_id": "701",
				"comment.user.login": "alice", "comment.path": "a.go", "comment.line": "3", "pull_request.number": "7",
			},
		},
		{
			name:    "issue_comment",
			payload: fakegithub.IssueCommentEvent("created", repo, 1, &pr, &pr.Comments[1], bob),
			common:  onRepo,
			want: map[string]string{
				"issue.number": "7", "issue.title": "Add the thing", "issue.state": "closed", "issue.user.login": "alice",
				"issue.updated_at":       "2026-03-01T17:00:00Z",
				"issue.pull_request.url": "https://api.github.com/repos/acme/api/pulls/7",
				"comment.id":             "602", "comment.node_id": "IC_602", "comment.user.login": "alice", "comment.body": "Second.",
				"comment.created_at": "2026-03-01T14:00:00Z", "comment.updated_at": "2026-03-01T15:00:00Z",
			},
		},
		{
			name:    "issues",
			payload: fakegithub.IssuesEvent("closed", repo, 1, &issue, bob),
			common:  onRepo,
			want: map[string]string{
				"action": "closed", "issue.number": "12", "issue.state": "closed", "issue.state_reason": "not_planned",
				"issue.comments": "1", "issue.updated_at": "2026-03-01T15:00:00Z",
			},
		},
		{
			name:    "issue labeled",
			payload: fakegithub.IssuesEvent("labeled", repo, 1, &issue, bob),
			common:  onRepo,
			want:    map[string]string{"action": "labeled", "label.name": "bug"},
		},
		{
			name:    "issue transferred",
			payload: fakegithub.IssuesEvent("transferred", repo, 1, &issue, bob, fakegithub.WithTransfer(web, &moved)),
			common:  onRepo,
			want: map[string]string{
				"changes.new_issue.number": "3", "changes.new_repository.id": "11", "changes.new_repository.name": "web",
			},
		},
		{
			name:    "comment on an issue",
			payload: fakegithub.IssueCommentOnIssueEvent("created", repo, 1, &issue, &issue.Comments[0], bob),
			common:  onRepo,
			want:    map[string]string{"issue.number": "12", "comment.id": "70", "comment.body": "Seen."},
		},
		{
			name:    "label renamed",
			payload: fakegithub.LabelEvent("edited", repo, 1, fakegithub.Label{Name: "defect", Color: "d73a4a"}, "bug", bob),
			common:  onRepo,
			want:    map[string]string{"label.name": "defect", "label.color": "d73a4a", "changes.name.from": "bug"},
		},
		{
			name:    "repository renamed",
			payload: fakegithub.RepositoryEvent("renamed", repo, 1, bob),
			common:  onRepo,
			want:    map[string]string{"action": "renamed", "changes.repository.name.from": "old-name"},
		},
		{
			name:    "check_suite",
			payload: fakegithub.CheckSuiteEvent(repo, 1, "head111", []int{7, 9}, bob),
			common:  onRepo,
			want: map[string]string{
				"action": "completed", "check_suite.head_sha": "head111",
				"check_suite.pull_requests.#0.number": "7", "check_suite.pull_requests.#1.number": "9",
			},
		},
		{
			name:    "status",
			payload: fakegithub.StatusEvent(repo, 1, "head111", bob),
			common:  onRepo,
			want:    map[string]string{"sha": "head111"},
		},
		{
			name:    "installation",
			payload: fakegithub.InstallationEvent("created", in, bob, *repo),
			common:  onOrg,
			want: map[string]string{
				"action": "created", "installation.account.login": "acme", "installation.account.id": "1000",
				"installation.account.type": "Organization", "installation.repository_selection": "all",
				"repositories.#0.id": "10", "repositories.#0.full_name": "acme/api", "repositories.#0.private": "true",
			},
		},
		{
			name:    "installation_repositories",
			payload: fakegithub.InstallationRepositoriesEvent("removed", in, bob, *repo),
			common:  onOrg,
			want:    map[string]string{"action": "removed", "repositories_removed.#0.name": "api", "repositories_added": "[]"},
		},
		{
			name:    "team",
			payload: fakegithub.TeamEvent("created", org, 1, team, bob),
			common:  onOrg,
			want:    map[string]string{"team.id": "900", "team.slug": "backend", "team.name": "Backend", "organization.login": "acme"},
		},
		{
			name:    "membership",
			payload: fakegithub.MembershipEvent("added", org, 1, team, alice, bob),
			common:  onOrg,
			want: map[string]string{
				"action": "added", "scope": "team", "member.login": "alice", "member.id": "101", "member.type": "User",
				"team.slug": "backend", "organization.id": "1000",
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			doc := roundTrip(t, tt.payload)
			check(t, doc, tt.common)
			check(t, doc, tt.want)
		})
	}

	t.Run("a review's pull request has no merge or sizes", func(t *testing.T) {
		t.Parallel()
		full := keys(t, roundTrip(t, fakegithub.PullRequestEvent("opened", repo, 1, &pr, bob)), "pull_request")
		slim := keys(t, roundTrip(t, fakegithub.PullRequestReviewEvent("submitted", repo, 1, &pr, &pr.Reviews[2], bob)), "pull_request")
		left := slices.DeleteFunc(full, func(key string) bool { return slices.Contains(slim, key) })
		want := []string{"additions", "changed_files", "comments", "deletions", "merged", "merged_by", "review_comments"}
		if !slices.Equal(left, want) {
			t.Errorf("a review's pull_request lacks %v of the full one, want %v", left, want)
		}
	})

	t.Run("an issue is not a pull request", func(t *testing.T) {
		t.Parallel()
		for _, payload := range []map[string]any{
			fakegithub.IssuesEvent("opened", repo, 1, &issue, bob),
			fakegithub.IssueCommentOnIssueEvent("created", repo, 1, &issue, &issue.Comments[0], bob),
		} {
			if got := keys(t, roundTrip(t, payload), "issue"); slices.Contains(got, "pull_request") {
				t.Errorf("issue keys = %v, want no pull_request", got)
			}
		}
		comment := keys(t, roundTrip(t, fakegithub.IssueCommentEvent("created", repo, 1, &pr, &pr.Comments[0], bob)), "issue")
		if !slices.Contains(comment, "pull_request") {
			t.Errorf("issue_comment issue keys = %v, want pull_request", comment)
		}
	})

	t.Run("ping", func(t *testing.T) {
		t.Parallel()
		check(t, roundTrip(t, fakegithub.Ping(1)), map[string]string{"hook.type": "App", "hook.app_id": "1"})
	})
}
