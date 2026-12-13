package user_test

import (
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"strings"
	"testing"
	"time"

	"golang.org/x/time/rate"

	"github.com/donaldgifford/lore/internal/github/user"
	"github.com/donaldgifford/lore/internal/platform/github"
	"github.com/donaldgifford/lore/test/fakegithub"
)

const (
	verifier    = "a-pkce-verifier-of-at-least-forty-three-characters"
	redirectURI = "https://lore.test/auth/github/callback"
)

var alice = fakegithub.User{ID: 101, Login: "alice", Name: "Alice A"}

// newFake serves acme/api (10, private) and acme/web (11) under
// installation 1, with alice holding push on api.
func newFake(t *testing.T) (*fakegithub.Server, *user.OAuth) {
	t.Helper()
	fake := fakegithub.New(t)
	fake.SetInstallations(fakegithub.Installation{ID: 1, Account: "acme", AccountID: 1000})
	fake.SetRepos(
		fakegithub.Repo{ID: 10, Owner: "acme", OwnerID: 1000, Name: "api", Private: true, InstallationID: 1},
		fakegithub.Repo{ID: 11, Owner: "acme", OwnerID: 1000, Name: "web", InstallationID: 1},
	)
	fake.SetPeople(fakegithub.Person{User: alice, Roles: map[int64]string{10: fakegithub.RolePush}, Orgs: []string{"acme"}})
	fake.SignIn("alice")
	id, secret := fake.OAuthClient()
	oauth, err := user.NewOAuth(id, secret, fake.BaseURL())
	if err != nil {
		t.Fatalf("NewOAuth() error = %v", err)
	}
	return fake, oauth
}

// code runs the browser's half of the flow.
func code(t *testing.T, fake *fakegithub.Server, oauth *user.OAuth) string {
	t.Helper()
	sum := sha256.Sum256([]byte(verifier))
	q := url.Values{
		"client_id": {oauth.ClientID()}, "redirect_uri": {redirectURI}, "state": {"s"},
		"code_challenge": {base64.RawURLEncoding.EncodeToString(sum[:])}, "code_challenge_method": {"S256"},
	}
	return fake.Authorize(t, oauth.AuthorizeURL()+"?"+q.Encode()).Query().Get("code")
}

func TestWebBase(t *testing.T) {
	tests := []struct {
		endpoint string
		want     string
		wantErr  bool
	}{
		{endpoint: "https://api.github.com", want: "https://github.com"},
		{endpoint: "https://github.example.com/api/v3", want: "https://github.example.com"},
		{endpoint: "http://127.0.0.1:4000/", want: "http://127.0.0.1:4000"},
		{endpoint: "not a url", wantErr: true},
	}
	for _, tt := range tests {
		got, err := user.WebBase(tt.endpoint)
		if got != tt.want || (err != nil) != tt.wantErr {
			t.Errorf("WebBase(%q) = %q, %v; want %q, error %v", tt.endpoint, got, err, tt.want, tt.wantErr)
		}
	}
}

func TestExchangeAndRefresh(t *testing.T) {
	fake, oauth := newFake(t)
	ctx := t.Context()
	before := time.Now()

	first, err := oauth.Exchange(ctx, code(t, fake, oauth), verifier, redirectURI)
	if err != nil {
		t.Fatalf("Exchange() error = %v", err)
	}
	if !strings.HasPrefix(first.Access, "ghu_") || !strings.HasPrefix(first.Refresh, "ghr_") {
		t.Errorf("Exchange() = tokens with the wrong prefixes")
	}
	if got := first.AccessExpiresAt.Sub(before); got < 7*time.Hour || got > 9*time.Hour {
		t.Errorf("access token expires in %v, want about 8 hours", got)
	}
	if !first.RefreshExpiresAt.After(first.AccessExpiresAt) {
		t.Errorf("refresh token expires %v, want after the access token's %v", first.RefreshExpiresAt, first.AccessExpiresAt)
	}

	second, err := oauth.Refresh(ctx, first.Refresh)
	if err != nil || second.Access == first.Access || second.Refresh == first.Refresh {
		t.Fatalf("Refresh() = a pair equal to the last, or %v", err)
	}

	refused := map[string]func() error{
		"a spent refresh token": func() error { _, err := oauth.Refresh(ctx, first.Refresh); return err },
		"a code used twice": func() error {
			c := code(t, fake, oauth)
			if _, err := oauth.Exchange(ctx, c, verifier, redirectURI); err != nil {
				return fmt.Errorf("first use: %w", err)
			}
			_, err := oauth.Exchange(ctx, c, verifier, redirectURI)
			return err
		},
		"the wrong verifier": func() error {
			_, err := oauth.Exchange(ctx, code(t, fake, oauth), "another verifier", redirectURI)
			return err
		},
		"another redirect": func() error {
			_, err := oauth.Exchange(ctx, code(t, fake, oauth), verifier, "https://evil.test/cb")
			return err
		},
	}
	for name, try := range refused {
		if err := try(); !errors.Is(err, user.ErrGrantRefused) {
			t.Errorf("%s: error = %v, want ErrGrantRefused", name, err)
		}
	}

	wrong, err := user.NewOAuth(oauth.ClientID(), "not the secret", fake.BaseURL())
	if err != nil {
		t.Fatal(err)
	}
	var grant *user.GrantError
	if _, err := wrong.Exchange(ctx, code(t, fake, oauth), verifier, redirectURI); !errors.As(err, &grant) || errors.Is(err, user.ErrGrantRefused) {
		t.Errorf("Exchange(wrong client secret) error = %v, want a GrantError that is not the grant's fault", err)
	}
}

func TestTokensDoNotPrint(t *testing.T) {
	tok := user.Tokens{Access: "ghu_secret", Refresh: "ghr_secret"}
	var b strings.Builder
	slog.New(slog.NewJSONHandler(&b, nil)).Info("tokens", "tokens", tok, "pointer", &tok)
	printed := fmt.Sprintf("%v %+v %#v %s", tok, tok, tok, &tok) + b.String()
	if strings.Contains(printed, "secret") {
		t.Errorf("a Tokens printed its tokens: %s", printed)
	}
}

func TestClient(t *testing.T) {
	fake, oauth := newFake(t)
	ctx := t.Context()
	tok, err := oauth.Exchange(ctx, code(t, fake, oauth), verifier, redirectURI)
	if err != nil {
		t.Fatalf("Exchange() error = %v", err)
	}
	c, err := user.New(tok.Access, fake.BaseURL(), github.WithRateLimit(rate.Inf, 1))
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}

	me, err := c.User(ctx)
	if err != nil || me.ID != alice.ID || me.Login != "alice" || me.Name != "Alice A" {
		t.Errorf("User() = %+v, %v, want alice", me, err)
	}
	installations, err := c.Installations(ctx)
	if err != nil || len(installations) != 1 || installations[0] != 1 {
		t.Errorf("Installations() = %v, %v, want [1]", installations, err)
	}
	repos, err := c.Repositories(ctx, 1)
	want := user.Repo{ID: 10, Permissions: user.Permissions{Pull: true, Triage: true, Push: true}}
	if err != nil || len(repos) != 1 || repos[0] != want {
		t.Errorf("Repositories(1) = %+v, %v, want only %+v: a public repository is not listed without a role", repos, err, want)
	}
	for org, want := range map[string]bool{"acme": true, "elsewhere": false} {
		if got, err := c.MemberOf(ctx, org); err != nil || got != want {
			t.Errorf("MemberOf(%s) = %v, %v, want %v", org, got, err, want)
		}
	}

	fake.RevokeAuthorization("alice")
	if _, err := c.User(ctx); !errors.Is(err, github.ErrUnauthorized) {
		t.Errorf("User() after the authorisation was revoked: error = %v, want ErrUnauthorized", err)
	}
}

func TestPullDiff(t *testing.T) {
	fake, oauth := newFake(t)
	fake.SetRepos(
		fakegithub.Repo{ID: 10, Owner: "acme", OwnerID: 1000, Name: "api", Private: true, InstallationID: 1},
		fakegithub.Repo{ID: 11, Owner: "acme", OwnerID: 1000, Name: "web", InstallationID: 1},
		fakegithub.Repo{ID: 12, Owner: "acme", OwnerID: 1000, Name: "vault", Private: true, InstallationID: 1},
	)
	files := []fakegithub.File{
		{Path: "a.go", Status: "MODIFIED", Additions: 1, Deletions: 1, Patch: "@@ -1 +1 @@\n-old\n+new"},
		{Path: "logo.png", Status: "ADDED"},
	}
	fake.SetPulls(
		fakegithub.PR{RepoID: 10, Number: 1, Files: files},
		fakegithub.PR{RepoID: 10, Number: 2, Files: files, DiffTooLarge: true},
		fakegithub.PR{RepoID: 12, Number: 1, Files: files},
	)
	ctx := t.Context()
	tok, err := oauth.Exchange(ctx, code(t, fake, oauth), verifier, redirectURI)
	if err != nil {
		t.Fatalf("Exchange() error = %v", err)
	}
	c, err := user.New(tok.Access, fake.BaseURL(), github.WithRateLimit(rate.Inf, 1))
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}

	diff, err := c.Diff(ctx, "acme", "api", 1)
	want := "diff --git a/a.go b/a.go\n--- a/a.go\n+++ b/a.go\n@@ -1 +1 @@\n-old\n+new\n"
	if err != nil || string(diff) != want {
		t.Errorf("Diff(acme/api#1) = %q, %v, want %q", diff, err, want)
	}
	if _, err := c.Diff(ctx, "acme", "api", 2); !errors.Is(err, user.ErrDiffTooLarge) {
		t.Errorf("Diff(acme/api#2) error = %v, want ErrDiffTooLarge", err)
	}
	if _, err := c.Diff(ctx, "acme", "vault", 1); !errors.Is(err, github.ErrNotFound) {
		t.Errorf("Diff(acme/vault#1) error = %v, want ErrNotFound: alice holds no role there", err)
	}

	got, more, err := c.Files(ctx, "acme", "api", 2)
	if err != nil || more || len(got) != 2 {
		t.Fatalf("Files(acme/api#2) = %+v, %v, %v, want two files and no more", got, more, err)
	}
	if got[0].Path != "a.go" || got[0].Status != "modified" || got[0].Patch == "" {
		t.Errorf("Files(acme/api#2)[0] = %+v, want a.go modified with its patch", got[0])
	}
	if got[1].Path != "logo.png" || got[1].Status != "added" || got[1].Patch != "" {
		t.Errorf("Files(acme/api#2)[1] = %+v, want logo.png added with no patch", got[1])
	}
}
