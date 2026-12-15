//go:build integration

package e2e_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"go.opentelemetry.io/otel"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"github.com/donaldgifford/lore/internal/api/gen"
	"github.com/donaldgifford/lore/internal/github/user"
	"github.com/donaldgifford/lore/internal/store"
	"github.com/donaldgifford/lore/internal/tokens"
	"github.com/donaldgifford/lore/test/fakegithub"
)

var org = fakegithub.User{ID: accountID, Login: account, Type: fakegithub.TypeOrganization}

// signedOut fails the test unless a person has nothing left that their
// authorisation gave them.
func (s *signInStack) signedOut(who fakegithub.User, session string) {
	s.t.Helper()
	if _, status := s.me(session); status != http.StatusUnauthorized {
		s.t.Errorf("GET /me as %s = %d, want 401", who.Login, status)
	}
	for _, table := range []string{"user_tokens", "sessions", "user_repo_access"} {
		if n := s.rows(table, who.ID); n != 0 {
			s.t.Errorf("%s has %d rows of %s, want 0", table, n, who.Login)
		}
	}
}

// markStale makes the next request of a person read their access from
// GitHub again.
func (s *signInStack) markStale(who fakegithub.User) {
	s.t.Helper()
	team := fakegithub.Team{ID: 50, Org: account, Slug: "eng", Name: "Eng"}
	s.deliver("membership", fakegithub.MembershipEvent("removed", org, installation.ID, &team, who, alice))
}

func TestSignIn(t *testing.T) {
	s := startSignIn(t)

	t.Run("an admin sees what their roles and the public repositories give", func(t *testing.T) {
		me, status := s.me(s.signIn("alice"))
		if status != http.StatusOK || me.Login != "alice" || !me.Admin || me.VisibleRepositories == nil || *me.VisibleRepositories != 2 {
			t.Errorf("GET /me as alice = %d %+v, want alice, an admin, seeing 2", status, me)
		}
	})
	t.Run("a listed login is not an admin", func(t *testing.T) {
		me, status := s.me(s.signIn("bob"))
		if status != http.StatusOK || me.Login != "bob" || me.Admin || me.VisibleRepositories == nil || *me.VisibleRepositories != 2 {
			t.Errorf("GET /me as bob = %d %+v, want bob, not an admin, seeing 2", status, me)
		}
	})
	t.Run("a member of a listed organisation sees only what is public", func(t *testing.T) {
		if got := s.visible(s.signIn("dave")); got != 1 {
			t.Errorf("dave sees %d repositories, want 1", got)
		}
	})
	t.Run("anyone else is refused and nothing of theirs is kept", func(t *testing.T) {
		a := s.createSession(s.authorize("carol"))
		if a.status != http.StatusForbidden {
			t.Errorf("sign in as carol = %d %s, want 403", a.status, a.body)
		}
		for _, table := range []string{"users", "user_tokens", "sessions"} {
			if n := s.rows(table, carol.ID); n != 0 {
				t.Errorf("%s has %d rows of carol, want 0", table, n)
			}
		}
	})
	t.Run("a code is good once", func(t *testing.T) {
		code := s.authorize("alice")
		if a := s.createSession(code); a.status != http.StatusCreated {
			t.Fatalf("first use = %d, want 201", a.status)
		}
		if a := s.createSession(code); a.status != http.StatusBadRequest {
			t.Errorf("second use = %d %s, want 400", a.status, a.body)
		}
	})
	t.Run("a session ends when it is deleted", func(t *testing.T) {
		session := s.signIn("bob")
		if a := s.call(http.MethodDelete, "/session", session, nil); a.status != http.StatusNoContent {
			t.Fatalf("DELETE /session = %d, want 204", a.status)
		}
		if _, status := s.me(session); status != http.StatusUnauthorized {
			t.Errorf("GET /me after sign-out = %d, want 401", status)
		}
	})
	t.Run("a made-up session is nobody", func(t *testing.T) {
		if _, status := s.me("lore_sess_" + strings.Repeat("A", 43)); status != http.StatusUnauthorized {
			t.Errorf("GET /me = %d, want 401", status)
		}
	})
}

// TestConcurrentRefresh is two replicas and many requests all finding
// the same person's token about to expire: GitHub is asked once, and
// everyone ends up with the pair it gave.
func TestConcurrentRefresh(t *testing.T) {
	s := startSignIn(t)
	s.gh.SetUserTokenTTL(time.Hour, 24*time.Hour)
	s.signIn("alice")
	refreshed := s.gh.Refreshes()
	s.gh.SetUserTokenTTL(10*time.Hour, 24*time.Hour)

	// 58 minutes on, the token has two minutes left.
	later := func() time.Time { return time.Now().Add(58 * time.Minute) }
	other, err := store.OpenAPI(t.Context(), s.apiPool.Config().ConnString())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(other.Close)
	replicas := []*tokens.Source{s.newSource(s.accounts, later), s.newSource(store.NewAccounts(other), later)}

	const each = 8
	errs := make(chan error, each*len(replicas))
	var wg sync.WaitGroup
	for _, src := range replicas {
		for range each {
			wg.Go(func() {
				errs <- src.Do(t.Context(), alice.ID, func(ctx context.Context, gh *user.Client) error {
					_, err := gh.User(ctx)
					return err
				})
			})
		}
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Errorf("Do() error = %v", err)
		}
	}
	if got := s.gh.Refreshes() - refreshed; got != 1 {
		t.Errorf("GitHub was asked to refresh %d times, want 1", got)
	}
	if got := s.gh.LiveUserTokens("alice"); got != 1 {
		t.Errorf("alice has %d live token pairs, want 1", got)
	}
}

func TestRevocation(t *testing.T) {
	s := startSignIn(t)

	t.Run("the webhook signs the person out", func(t *testing.T) {
		session := s.signIn("bob")
		s.gh.RevokeAuthorization("bob")
		s.deliver("github_app_authorization", fakegithub.AuthorizationRevokedEvent(bob))
		s.signedOut(bob, session)
	})
	t.Run("a refused token signs the person out when the webhook never came", func(t *testing.T) {
		session := s.signIn("alice")
		s.visible(session)
		s.gh.RevokeAuthorization("alice")
		// Their listing is fresh, so nothing asks GitHub yet.
		if got := s.visible(session); got != 2 {
			t.Fatalf("alice sees %d before anything asks GitHub, want 2", got)
		}
		s.markStale(alice)
		s.signedOut(alice, session)
	})
	t.Run("an expired refresh token signs the person out", func(t *testing.T) {
		session := s.signIn("dave")
		farOff := s.newSource(s.accounts, func() time.Time { return time.Now().Add(365 * 24 * time.Hour) })
		err := farOff.Do(t.Context(), dave.ID, func(context.Context, *user.Client) error {
			t.Error("fn was called with a token that had expired")
			return nil
		})
		if !errors.Is(err, tokens.ErrRevoked) {
			t.Errorf("Do() error = %v, want ErrRevoked", err)
		}
		s.signedOut(dave, session)
	})
	t.Run("a listing that finishes after the sign-out is not kept", func(t *testing.T) {
		s.signIn("bob")
		started := time.Now()
		if err := s.accounts.Revoke(t.Context(), bob.ID); err != nil {
			t.Fatal(err)
		}
		err := s.accounts.ReplaceAccess(t.Context(), bob.ID, started, []store.RepoAccess{{RepoID: api.ID, Pull: true}})
		if !errors.Is(err, store.ErrNotFound) {
			t.Errorf("ReplaceAccess() error = %v, want ErrNotFound", err)
		}
		if n := s.rows("user_repo_access", bob.ID); n != 0 {
			t.Errorf("user_repo_access has %d rows of bob, want 0", n)
		}
	})
}

// TestAccessChanges is GitHub taking a role away: the person keeps what
// was cached until a webhook says their access changed, and then loses
// it on their next request.
func TestAccessChanges(t *testing.T) {
	s := startSignIn(t)
	session := s.signIn("bob")
	if got := s.visible(session); got != 2 {
		t.Fatalf("bob sees %d, want 2", got)
	}

	s.gh.SetRole("bob", api.ID, "")
	if got := s.visible(session); got != 2 {
		t.Errorf("bob sees %d before the webhook, want the cached 2", got)
	}
	s.markStale(bob)
	if got := s.visible(session); got != 1 {
		t.Errorf("bob sees %d after the webhook, want 1", got)
	}

	t.Run("someone taken off the sign-in list is signed out at the next refresh", func(t *testing.T) {
		dsession := s.signIn("dave")
		s.gh.SetPeople(fakegithub.Person{User: dave})
		s.markStale(dave)
		if _, status := s.me(dsession); status != http.StatusUnauthorized {
			t.Errorf("GET /me as dave = %d, want 401", status)
		}
	})
}

// TestNothingLeaks is the visibility harness: someone with no role on a
// private repository gets byte-identical answers from every probed
// operation whether or not the repository and everything in it exist.
// The repository holds pull requests that would be in every view of
// their inbox if they could see it.
func TestNothingLeaks(t *testing.T) {
	s := startSignIn(t)
	outsider, insider := s.signIn("dave"), s.signIn("alice")
	// The outsider's inbox is not empty: an answer that never changes
	// because it never holds anything would prove nothing.
	s.seedInbox(&web, dave, "public")

	ask := func(session string) map[string][]byte {
		out := make(map[string][]byte)
		for id, calls := range probes {
			for _, p := range calls {
				var body any
				if p.body != "" {
					body = json.RawMessage(p.body)
				}
				want := p.status
				if want == 0 {
					want = http.StatusOK
				}
				a := s.call(p.method, p.path, session, body)
				if a.status != want {
					t.Fatalf("%s: %s %s = %d %s, want %d", id, p.method, p.path, a.status, a.body, want)
				}
				if want != http.StatusOK {
					// A problem names the request it answers, which is
					// new every time. Everything else has to match.
					var problem gen.Problem
					if err := json.Unmarshal(a.body, &problem); err != nil {
						t.Fatalf("%s: %s %s answered %s, which is not a problem: %v", id, p.method, p.path, a.body, err)
					}
					problem.RequestId = nil
					raw, err := json.Marshal(problem)
					if err != nil {
						t.Fatal(err)
					}
					a.body = raw
				}
				out[id+" "+p.method+" "+p.path] = a.body
			}
		}
		return out
	}
	counts := func(session string) map[string]int {
		var inbox gen.Inbox
		if err := json.Unmarshal(s.call(http.MethodGet, "/inbox", session, nil).body, &inbox); err != nil {
			t.Fatal(err)
		}
		out := make(map[string]int)
		for _, v := range inbox.Views {
			out[v.Id] = v.Count
		}
		return out
	}
	// The probes include writes of the outsider's own draft, and a map
	// is walked in no order: one pass first, so every later read finds
	// the draft already there.
	ask(outsider)
	before, insiderBefore, insiderInbox := ask(outsider), s.visible(insider), counts(insider)
	for view, n := range counts(outsider) {
		if n == 0 {
			t.Fatalf("the outsider's %s is empty before the canary: the comparison would be vacuous", view)
		}
	}

	if vault.Name != canaryRepo {
		t.Fatalf("the canary repository is %q and the probes narrow to %q", vault.Name, canaryRepo)
	}
	s.seed(&vault)
	s.seedInbox(&vault, dave, "canarytext")
	s.deliver("installation_repositories", fakegithub.InstallationRepositoriesEvent("added", &installation, alice, vault))

	// The control: it is all there for someone who holds a role.
	if got := s.visible(insider); got != insiderBefore+1 {
		t.Fatalf("alice sees %d after the private repository appeared, want %d", got, insiderBefore+1)
	}
	if got := counts(insider)["needs-review"]; got != insiderInbox["needs-review"]+1 {
		t.Fatalf("alice's needs-review = %d after the canary, want %d", got, insiderInbox["needs-review"]+1)
	}
	narrowed := s.call(http.MethodGet, "/inbox/needs-review?repo="+canaryRepo, insider, nil)
	if !strings.Contains(string(narrowed.body), "canarytext") {
		t.Fatalf("alice's view of the canary does not show it: %s", narrowed.body)
	}
	for _, path := range []string{
		canaryPull, canaryPull + "/diff", canaryPull + "/comments", canaryThread, canaryThread + "/entries",
		"/search?q=canarytext", "/search?q=canarytext&in=comments", "/search?q=path:canarytext", "/search?q=label:canarytext-label",
	} {
		a := s.call(http.MethodGet, path, insider, nil)
		if a.status != http.StatusOK || !strings.Contains(string(a.body), "canarytext") {
			t.Fatalf("alice's GET %s = %d %s, want 200 showing the canary", path, a.status, a.body)
		}
	}

	for call, body := range ask(outsider) {
		if !bytes.Equal(body, before[call]) {
			t.Errorf("%s changed when a private repository appeared:\n before %s\n after  %s", call, before[call], body)
		}
		if hit, found := containsAny(string(body), []string{vault.Name, "4444444", "canarytext"}); found && !strings.Contains(call, "/search") {
			t.Errorf("%s mentions %q", call, hit)
		}
	}

	// A search echoes how it read the query, so the name it was asked
	// for is in its answer: past that, a repository the outsider cannot
	// see and one that does not exist answer alike, and no search
	// answer holds the canary's text beyond the query's own words.
	hidden := s.call(http.MethodGet, "/search?q=repo:acme/"+canaryRepo, outsider, nil)
	missing := s.call(http.MethodGet, "/search?q=repo:acme/no-such-repo", outsider, nil)
	if hidden.status != http.StatusOK || !bytes.Equal(bytes.ReplaceAll(hidden.body, []byte(canaryRepo), []byte("no-such-repo")), missing.body) {
		t.Errorf("repo: of a hidden and of a missing repository differ:\n hidden  %s\n missing %s", hidden.body, missing.body)
	}
	for call, body := range ask(outsider) {
		if !strings.Contains(call, "/search") {
			continue
		}
		var res gen.SearchResult
		if err := json.Unmarshal(body, &res); err != nil {
			t.Fatalf("%s: %v", call, err)
		}
		res.Query = gen.SearchQuery{}
		raw, err := json.Marshal(res)
		if err != nil {
			t.Fatal(err)
		}
		if hit, found := containsAny(string(raw), []string{vault.Name, "4444444", "canarytext"}); found {
			t.Errorf("%s mentions %q beyond the query", call, hit)
		}
	}
}

// TestNoSecretInLogs runs a sign-in, a refresh and a sign-out at debug
// level and looks for anything that should never be written down.
//
// It also records every span, and holds the spans to the same standard,
// and both to never naming the private repository (IMPL-0002 Phase 2).
func TestNoSecretInLogs(t *testing.T) {
	spans := recordSpans(t)
	s := startSignIn(t)
	session := s.signIn("alice")
	s.createSession("not-a-code")
	s.createSession(s.authorize("carol"))
	later := s.newSource(s.accounts, func() time.Time { return time.Now().Add(fakegithub.DefaultAccessTTL) })
	if err := later.Do(t.Context(), alice.ID, func(ctx context.Context, gh *user.Client) error {
		_, err := gh.User(ctx)
		return err
	}); err != nil {
		t.Fatalf("Do() error = %v", err)
	}
	s.markStale(alice)
	s.visible(session)
	s.call(http.MethodDelete, "/session", session, nil)
	s.gh.RevokeAuthorization("alice")
	s.deliver("github_app_authorization", fakegithub.AuthorizationRevokedEvent(alice))
	s.cache.Close()

	logs := s.logs.String()
	if !strings.Contains(logs, "signed in") {
		t.Fatal("the log has no sign-in in it: nothing was checked")
	}
	if hit, found := containsAny(logs, s.secrets()); found {
		t.Errorf("the log contains a secret beginning %q", hit[:6])
	}
	if strings.Contains(logs, vault.Name) {
		t.Errorf("the log names the private repository %s", vault.Name)
	}

	exported := describeSpans(spans.Ended())
	if !strings.Contains(exported, "github GET") || !strings.Contains(exported, "db ") {
		t.Fatalf("no GitHub or database span was recorded: nothing was checked\n%s", exported)
	}
	if hit, found := containsAny(exported, s.secrets()); found {
		t.Errorf("a span contains a secret beginning %q", hit[:6])
	}
	if strings.Contains(exported, vault.Name) {
		t.Errorf("a span names the private repository %s", vault.Name)
	}
}

// recordSpans installs a tracer provider that keeps every span, for the
// length of the test.
func recordSpans(t *testing.T) *tracetest.SpanRecorder {
	t.Helper()
	rec := tracetest.NewSpanRecorder()
	prev := otel.GetTracerProvider()
	otel.SetTracerProvider(sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(rec)))
	t.Cleanup(func() { otel.SetTracerProvider(prev) })
	return rec
}

// describeSpans is everything a span exporter would send of each span:
// name, attributes, events, links and status.
func describeSpans(spans []sdktrace.ReadOnlySpan) string {
	var b strings.Builder
	for _, sp := range spans {
		fmt.Fprintf(&b, "%s status=%s %s\n", sp.Name(), sp.Status().Code, sp.Status().Description)
		for _, a := range sp.Attributes() {
			fmt.Fprintf(&b, "  %s=%s\n", a.Key, a.Value.String())
		}
		for _, e := range sp.Events() {
			fmt.Fprintf(&b, "  event %s\n", e.Name)
			for _, a := range e.Attributes {
				fmt.Fprintf(&b, "    %s=%s\n", a.Key, a.Value.String())
			}
		}
		for _, l := range sp.Links() {
			fmt.Fprintf(&b, "  link %s\n", l.SpanContext.TraceID())
		}
	}
	return b.String()
}

// TestStatusNamesNothing: the status, which anyone may read, names no
// repository, account or installation and holds no number, so it counts
// nothing either; its detail is for admins, and names them.
func TestStatusNamesNothing(t *testing.T) {
	s := startSignIn(t)
	s.seed(&vault)
	_, err := s.writer.AppendAndApply(t.Context(), store.Event{
		Key: "seed:installation", Source: store.SourceSync, InstallationID: installation.ID, ObservedAt: s.now(),
		Mutation: &store.InstallationUpserted{Installation: store.Installation{
			ID: installation.ID, App: appName, Account: store.User{ID: accountID, Login: account, Type: "Organization"}, RepositorySelection: "all",
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	s.status.Refresh(t.Context())

	res := s.call(http.MethodGet, "/status", "", nil)
	if res.status != http.StatusOK {
		t.Fatalf("GET /status = %d %s", res.status, res.body)
	}
	// api and web are words a status could hold for itself: every name
	// is held to whole values, and the longer ones to any part of one.
	if hit, found := containsAny(string(res.body), []string{vault.Name, account, fmt.Sprint(vault.ID)}); found {
		t.Errorf("GET /status names %q: %s", hit, res.body)
	}
	names := map[string]bool{api.Name: true, web.Name: true, account + "/" + api.Name: true, fmt.Sprint(installation.ID): true}
	var doc any
	if err := json.Unmarshal(res.body, &doc); err != nil {
		t.Fatal(err)
	}
	var walk func(path string, v any)
	walk = func(path string, v any) {
		switch v := v.(type) {
		case float64:
			t.Errorf("GET /status holds a number at %s: %v", path, v)
		case string:
			if names[v] && !strings.HasSuffix(path, ".id") {
				t.Errorf("GET /status names %q at %s", v, path)
			}
		case map[string]any:
			for k, x := range v {
				walk(path+"."+k, x)
			}
		case []any:
			for i, x := range v {
				walk(fmt.Sprintf("%s[%d]", path, i), x)
			}
		}
	}
	walk("$", doc)
	var st gen.Status
	if err := json.Unmarshal(res.body, &st); err != nil {
		t.Fatal(err)
	}
	if st.CheckedAt == nil || len(st.Components) == 0 {
		t.Errorf("GET /status = %s, want a refreshed report", res.body)
	}
	for _, c := range st.Components {
		if c.Id == gen.Postgres && c.State != gen.Operational {
			t.Errorf("postgres = %s through the api role's grants, want operational", c.State)
		}
	}

	if got := s.call(http.MethodGet, "/status/sync", s.signIn("bob"), nil); got.status != http.StatusForbidden {
		t.Errorf("GET /status/sync as bob = %d, want 403", got.status)
	}
	got := s.call(http.MethodGet, "/status/sync", s.signIn("alice"), nil)
	var sync gen.SyncStatus
	if err := json.Unmarshal(got.body, &sync); err != nil || got.status != http.StatusOK {
		t.Fatalf("GET /status/sync as alice = %d %s", got.status, got.body)
	}
	if len(sync.Installations) != 1 || len(sync.Installations[0].Repositories) != 3 {
		t.Errorf("GET /status/sync = %s, want the installation and its three repositories", got.body)
	}
}
