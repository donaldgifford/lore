//go:build integration

package e2e_test

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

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
// operation whether or not the repository exists.
func TestNothingLeaks(t *testing.T) {
	s := startSignIn(t)
	outsider, insider := s.signIn("dave"), s.signIn("alice")

	ask := func(session string) map[string][]byte {
		out := make(map[string][]byte)
		for id, calls := range probes {
			for _, p := range calls {
				a := s.call(p.method, p.path, session, nil)
				if a.status != http.StatusOK {
					t.Fatalf("%s: %s %s = %d, want 200", id, p.method, p.path, a.status)
				}
				out[id+" "+p.method+" "+p.path] = a.body
			}
		}
		return out
	}
	before, insiderBefore := ask(outsider), s.visible(insider)

	s.seed(&vault)
	s.deliver("installation_repositories", fakegithub.InstallationRepositoriesEvent("added", &installation, alice, vault))

	// The control: the repository is there for someone who holds a role.
	if got := s.visible(insider); got != insiderBefore+1 {
		t.Fatalf("alice sees %d after the private repository appeared, want %d", got, insiderBefore+1)
	}
	for call, body := range ask(outsider) {
		if !bytes.Equal(body, before[call]) {
			t.Errorf("%s changed when a private repository appeared:\n before %s\n after  %s", call, before[call], body)
		}
		if hit, found := containsAny(string(body), []string{vault.Name, "4444444"}); found {
			t.Errorf("%s mentions %q", call, hit)
		}
	}
}

// TestNoSecretInLogs runs a sign-in, a refresh and a sign-out at debug
// level and looks for anything that should never be written down.
func TestNoSecretInLogs(t *testing.T) {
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
}
