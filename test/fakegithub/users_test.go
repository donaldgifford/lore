package fakegithub_test

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/donaldgifford/lore/test/fakegithub"
)

const verifier = "a-pkce-verifier-of-at-least-forty-three-characters"

// challenge is the S256 challenge of verifier.
const challenge = "8UJ-9DcSlyV9WN-16QzHftPpIJPkFaYiUD26Y-zKOvw"

// tokens is the token endpoint's answer.
type tokens struct {
	Access         string `json:"access_token"`
	Refresh        string `json:"refresh_token"`
	ExpiresIn      int    `json:"expires_in"`
	RefreshExpires int    `json:"refresh_token_expires_in"`
	Error          string `json:"error"`
}

// exchange posts a form to the token endpoint with the fake's client
// credentials.
func exchange(t *testing.T, fake *fakegithub.Server, form url.Values) tokens {
	t.Helper()
	id, secret := fake.OAuthClient()
	form.Set("client_id", id)
	form.Set("client_secret", secret)
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, fake.URL+fakegithub.AccessTokenPath, strings.NewReader(form.Encode()))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var out tokens
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatalf("decode token answer: %v", err)
	}
	return out
}

// into decodes an answer's body into out.
func into(t *testing.T, a answer, out any) {
	t.Helper()
	if a.status != http.StatusOK {
		t.Fatalf("answer = %d %s, want 200", a.status, a.body)
	}
	if err := json.Unmarshal(a.body, out); err != nil {
		t.Fatalf("decode %s: %v", a.body, err)
	}
}

// authorize runs the browser's half of the flow and returns the code.
func authorize(t *testing.T, fake *fakegithub.Server) string {
	t.Helper()
	id, _ := fake.OAuthClient()
	q := url.Values{
		"client_id": {id}, "redirect_uri": {"http://lore.test/auth/github/callback"}, "state": {"s1"},
		"code_challenge": {challenge}, "code_challenge_method": {"S256"},
	}
	back := fake.Authorize(t, fake.URL+fakegithub.AuthorizePath+"?"+q.Encode())
	if back.Host != "lore.test" || back.Query().Get("state") != "s1" {
		t.Fatalf("authorize sent the browser to %s, want the redirect_uri with the state", back)
	}
	return back.Query().Get("code")
}

func TestWebFlow(t *testing.T) {
	fake := newFake(t)
	fake.SetPeople(fakegithub.Person{User: alice, Roles: map[int64]string{10: fakegithub.RolePush}, Orgs: []string{"acme"}})
	fake.SignIn("alice")

	code := authorize(t, fake)
	if got := exchange(t, fake, url.Values{"code": {code}, "code_verifier": {"the wrong verifier"}}); got.Error != fakegithub.ErrBadCode {
		t.Errorf("exchange with the wrong verifier = %+v, want %s", got, fakegithub.ErrBadCode)
	}
	if got := exchange(t, fake, url.Values{"code": {code}, "code_verifier": {verifier}}); got.Error != fakegithub.ErrBadCode {
		t.Errorf("exchange of a code already tried = %+v, want %s: a code is good once", got, fakegithub.ErrBadCode)
	}

	first := exchange(t, fake, url.Values{"code": {authorize(t, fake)}, "code_verifier": {verifier}})
	if first.Error != "" || !strings.HasPrefix(first.Access, "ghu_") || !strings.HasPrefix(first.Refresh, "ghr_") || first.ExpiresIn != 28800 {
		t.Fatalf("exchange = %+v, want a ghu_ and a ghr_ token good for 8 hours", first)
	}

	second := exchange(t, fake, url.Values{"grant_type": {"refresh_token"}, "refresh_token": {first.Refresh}})
	if second.Error != "" || second.Access == first.Access || second.Refresh == first.Refresh {
		t.Fatalf("refresh = %+v, want a new pair", second)
	}
	if got := exchange(
		t,
		fake,
		url.Values{"grant_type": {"refresh_token"}, "refresh_token": {first.Refresh}},
	); got.Error != fakegithub.ErrBadRefreshToken {
		t.Errorf("second use of a refresh token = %+v, want %s", got, fakegithub.ErrBadRefreshToken)
	}
	if got := call(t, http.MethodGet, fake.BaseURL()+"user", first.Access, nil); got.status != http.StatusUnauthorized {
		t.Errorf("GET /user with a replaced token = %d, want 401", got.status)
	}
	if got, want := fake.Exchanges(), 1; got != want {
		t.Errorf("Exchanges() = %d, want %d", got, want)
	}
	if got := fake.Refreshes(); got != 1 || fake.LiveUserTokens("alice") != 1 || len(fake.UserTokens("alice")) != 4 {
		t.Errorf("Refreshes() = %d with %d live pairs and %d tokens issued, want 1, 1 and 4",
			got, fake.LiveUserTokens("alice"), len(fake.UserTokens("alice")))
	}

	fake.DenyAuthorization(true)
	id, _ := fake.OAuthClient()
	back := fake.Authorize(t, fake.URL+fakegithub.AuthorizePath+"?client_id="+id+"&state=s2&redirect_uri=http%3A%2F%2Flore.test%2Fcb")
	if back.Query().Get("error") != "access_denied" || back.Query().Get("code") != "" || back.Query().Get("state") != "s2" {
		t.Errorf("a refused authorisation came back as %s, want error=access_denied and no code", back)
	}
}

func TestUserEndpoints(t *testing.T) {
	fake := newFake(t)
	fake.SetPeople(
		fakegithub.Person{User: alice, Roles: map[int64]string{10: fakegithub.RolePush}, Orgs: []string{"acme"}},
		fakegithub.Person{User: bob},
	)
	fake.SignIn("alice")
	tok := exchange(t, fake, url.Values{"code": {authorize(t, fake)}, "code_verifier": {verifier}}).Access

	var user struct {
		ID    int64  `json:"id"`
		Login string `json:"login"`
	}
	into(t, call(t, http.MethodGet, fake.BaseURL()+"user", tok, nil), &user)
	if user.ID != alice.ID || user.Login != "alice" {
		t.Errorf("GET /user = %+v, want alice", user)
	}

	var installations struct {
		Total         int `json:"total_count"`
		Installations []struct {
			ID int64 `json:"id"`
		} `json:"installations"`
	}
	into(t, call(t, http.MethodGet, fake.BaseURL()+"user/installations", tok, nil), &installations)
	if installations.Total != 1 || installations.Installations[0].ID != 1 {
		t.Errorf("GET /user/installations = %+v, want only installation 1, where alice holds a role", installations)
	}

	var repos struct {
		Total        int `json:"total_count"`
		Repositories []struct {
			ID          int64           `json:"id"`
			Permissions map[string]bool `json:"permissions"`
		} `json:"repositories"`
	}
	into(t, call(t, http.MethodGet, fake.BaseURL()+"user/installations/1/repositories", tok, nil), &repos)
	if repos.Total != 1 || repos.Repositories[0].ID != 10 {
		t.Fatalf("repositories of installation 1 for alice = %+v, want only acme/api", repos)
	}
	perms := repos.Repositories[0].Permissions
	if !perms["pull"] || !perms["triage"] || !perms["push"] || perms["maintain"] || perms["admin"] {
		t.Errorf("permissions for the push role = %v, want pull, triage and push", perms)
	}

	if got := call(t, http.MethodGet, fake.BaseURL()+"user/memberships/orgs/acme", tok, nil); got.status != http.StatusOK {
		t.Errorf("membership of acme = %d, want 200", got.status)
	}
	if got := call(t, http.MethodGet, fake.BaseURL()+"user/memberships/orgs/other", tok, nil); got.status != http.StatusNotFound {
		t.Errorf("membership of another organisation = %d, want 404", got.status)
	}

	fake.SetRole("alice", 11, fakegithub.RoleAdmin)
	into(t, call(t, http.MethodGet, fake.BaseURL()+"user/installations/1/repositories", tok, nil), &repos)
	if repos.Total != 2 {
		t.Errorf("repositories after a new role = %d, want 2", repos.Total)
	}

	fake.ExpireAccessTokens("alice")
	if got := call(t, http.MethodGet, fake.BaseURL()+"user", tok, nil); got.status != http.StatusUnauthorized {
		t.Errorf("GET /user with an expired token = %d, want 401", got.status)
	}
	fake.RevokeAuthorization("alice")
	if fake.LiveUserTokens("alice") != 0 {
		t.Error("a revoked authorisation left a live token pair")
	}
	if got := fake.Writes(); len(got) != 0 {
		t.Errorf("Writes() = %+v, want none: signing in changes nothing on GitHub", got)
	}
}
