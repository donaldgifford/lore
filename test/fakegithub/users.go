package fakegithub

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

// Roles a person can hold on a repository, least first. Each includes
// the ones before it.
const (
	RolePull     = "pull"
	RoleTriage   = "triage"
	RolePush     = "push"
	RoleMaintain = "maintain"
	RoleAdmin    = "admin"
)

// roles is every role, least first.
var roles = []string{RolePull, RoleTriage, RolePush, RoleMaintain, RoleAdmin}

// Errors of the token endpoint, which GitHub reports in a 200.
const (
	ErrBadCode         = "bad_verification_code"
	ErrBadRefreshToken = "bad_refresh_token"
	ErrBadClient       = "incorrect_client_credentials"
	ErrRedirectURI     = "redirect_uri_mismatch"
)

// Paths of the web flow and of the endpoints a user token reads.
const (
	AuthorizePath   = "/login/oauth/authorize"
	AccessTokenPath = "/login/oauth/access_token" //nolint:gosec // G101: a path, not a credential
	userPath        = "/user"
	keyTotalCount   = "total_count"

	userInstallationsPath = "/user/installations"
	userMembershipsPrefix = "/user/memberships/orgs/"
)

// Lifetimes of a user's tokens, as GitHub issues them.
const (
	DefaultAccessTTL  = 8 * time.Hour
	DefaultRefreshTTL = 182 * 24 * time.Hour
)

// Person is someone who can authorise the App.
type Person struct {
	User

	// Roles is the role the person holds on each repository, by
	// repository id. GitHub lists a repository for a person only when
	// they hold a role on it, public or not.
	Roles map[int64]string
	// Orgs are the organisations the person is an active member of.
	Orgs []string
}

// code is an authorisation waiting to be exchanged.
type code struct {
	login       string
	redirectURI string
	challenge   string
}

// grant is one pair of user tokens.
type grant struct {
	login          string
	access         string
	refresh        string
	accessExpires  time.Time
	refreshExpires time.Time
	// dead is set when the pair was replaced by a refresh or revoked.
	dead bool
}

// users is the fake's state for the web flow.
type users struct {
	clientID     string
	clientSecret string
	people       []Person
	browser      string
	deny         bool
	accessTTL    time.Duration
	refreshTTL   time.Duration
	codes        map[string]code
	grants       []*grant
	exchanges    int
	refreshes    int
}

func newUsers() users {
	return users{ //nolint:gosec // G101: the fake's own client secret
		clientID: "Iv23liFakeClientId", clientSecret: "fake-client-secret",
		accessTTL: DefaultAccessTTL, refreshTTL: DefaultRefreshTTL,
		codes: make(map[string]code),
	}
}

// SetOAuthClient sets the client id and secret the web flow accepts.
func (s *Server) SetOAuthClient(clientID, clientSecret string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.users.clientID, s.users.clientSecret = clientID, clientSecret
}

// OAuthClient returns the client id and secret the web flow accepts.
func (s *Server) OAuthClient() (clientID, clientSecret string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.users.clientID, s.users.clientSecret
}

// SetPeople replaces the people who can authorise the App.
func (s *Server) SetPeople(people ...Person) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.users.people = slices.Clone(people)
}

// SetRole gives a person a role on a repository, or takes it away when
// role is empty. It reports whether the person exists.
func (s *Server) SetRole(login string, repoID int64, role string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.personLocked(login)
	if p == nil {
		return false
	}
	if role == "" {
		delete(p.Roles, repoID)
		return true
	}
	if p.Roles == nil {
		p.Roles = make(map[int64]string)
	}
	p.Roles[repoID] = role
	return true
}

// SignIn sets who is signed in to GitHub in the browser: the person the
// next authorisation is for. An empty login signs out.
func (s *Server) SignIn(login string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.users.browser = login
}

// DenyAuthorization makes the person at the browser refuse the App, so
// the flow comes back with error=access_denied.
func (s *Server) DenyAuthorization(deny bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.users.deny = deny
}

// SetUserTokenTTL sets how long the user tokens issued from now on live.
func (s *Server) SetUserTokenTTL(access, refresh time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.users.accessTTL, s.users.refreshTTL = access, refresh
}

// RevokeAuthorization ends every token of a person, as GitHub does when
// they revoke the App. The webhook is the caller's to send: see
// AuthorizationRevokedEvent.
func (s *Server) RevokeAuthorization(login string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, g := range s.users.grants {
		if g.login == login {
			g.dead = true
		}
	}
}

// ExpireAccessTokens makes a person's access tokens expire now. Their
// refresh tokens stay good.
func (s *Server) ExpireAccessTokens(login string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, g := range s.users.grants {
		if g.login == login {
			g.accessExpires = time.Now().Add(-time.Second)
		}
	}
}

// ExpireRefreshTokens makes a person's refresh tokens expire now.
func (s *Server) ExpireRefreshTokens(login string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, g := range s.users.grants {
		if g.login == login {
			g.refreshExpires = time.Now().Add(-time.Second)
		}
	}
}

// UserTokens returns every access and refresh token issued to a person,
// live or not, so a test can check that none of them leaked.
func (s *Server) UserTokens(login string) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []string
	for _, g := range s.users.grants {
		if g.login == login {
			out = append(out, g.access, g.refresh)
		}
	}
	return out
}

// LiveUserTokens is how many token pairs of a person are still good.
func (s *Server) LiveUserTokens(login string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	n := 0
	for _, g := range s.users.grants {
		if g.login == login && !g.dead && now.Before(g.refreshExpires) {
			n++
		}
	}
	return n
}

// Exchanges is how many codes were exchanged for tokens, and Refreshes
// how many refresh tokens were.
func (s *Server) Exchanges() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.users.exchanges
}

// Refreshes is how many times a refresh token was exchanged for a new
// pair.
func (s *Server) Refreshes() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.users.refreshes
}

// Authorize is the browser's half of the web flow: it opens authorizeURL
// as the person signed in (see SignIn) and returns where GitHub sends the
// browser back to, with the code and state in its query.
func (s *Server) Authorize(tb testing.TB, authorizeURL string) *url.URL {
	tb.Helper()
	req, err := http.NewRequestWithContext(tb.Context(), http.MethodGet, authorizeURL, http.NoBody)
	if err != nil {
		tb.Fatalf("fakegithub: authorize request: %v", err)
	}
	browser := &http.Client{
		Transport:     s.client.Transport,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	resp, err := browser.Do(req)
	if err != nil {
		tb.Fatalf("fakegithub: authorize: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusFound {
		tb.Fatalf("fakegithub: authorize answered %d, want a redirect", resp.StatusCode)
	}
	back, err := resp.Location()
	if err != nil {
		tb.Fatalf("fakegithub: authorize redirect: %v", err)
	}
	return back
}

// AuthorizationRevokedEvent is the github_app_authorization event GitHub
// sends when a person revokes the App. It names no installation.
func AuthorizationRevokedEvent(sender User) map[string]any {
	return map[string]any{keyAction: "revoked", "sender": userJSON(sender)}
}

// personLocked is the person with login, or nil. s.mu is held.
func (s *Server) personLocked(login string) *Person {
	for i := range s.users.people {
		if strings.EqualFold(s.users.people[i].Login, login) {
			return &s.users.people[i]
		}
	}
	return nil
}

func randomToken(prefix string) string {
	var b [20]byte
	// crypto/rand.Read never fails.
	_, _ = rand.Read(b[:])
	return prefix + hex.EncodeToString(b[:])
}

// authorize is GET /login/oauth/authorize: the person at the browser
// approves, and the browser is sent back with a code.
func (s *Server) authorize(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	s.mu.Lock()
	defer s.mu.Unlock()
	back, err := url.Parse(q.Get("redirect_uri"))
	switch {
	case q.Get("client_id") != s.users.clientID:
		notFound(w)
		return
	case err != nil || !back.IsAbs():
		writeJSON(w, http.StatusBadRequest, message("fakegithub: authorize needs an absolute redirect_uri"))
		return
	case s.personLocked(s.users.browser) == nil:
		writeJSON(w, http.StatusUnauthorized, message("fakegithub: nobody is signed in at the browser; see SignIn"))
		return
	case q.Get("code_challenge") != "" && q.Get("code_challenge_method") != "S256":
		writeJSON(w, http.StatusBadRequest, message("fakegithub: code_challenge_method must be S256"))
		return
	}
	answer := url.Values{}
	if state := q.Get("state"); state != "" {
		answer.Set("state", state)
	}
	if s.users.deny {
		answer.Set("error", "access_denied")
		answer.Set("error_description", "The user has denied your application access.")
	} else {
		c := randomToken("")
		s.users.codes[c] = code{login: s.users.browser, redirectURI: q.Get("redirect_uri"), challenge: q.Get("code_challenge")}
		answer.Set("code", c)
	}
	back.RawQuery = answer.Encode()
	http.Redirect(w, r, back.String(), http.StatusFound) //nolint:gosec // G710: a fake, redirecting as GitHub does
}

// tokenForm is the token endpoint's request, which GitHub takes as a
// form or as JSON.
func tokenForm(r *http.Request) url.Values {
	if strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		var body map[string]string
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			return url.Values{}
		}
		form := url.Values{}
		for k, v := range body {
			form.Set(k, v)
		}
		return form
	}
	if err := r.ParseForm(); err != nil {
		return url.Values{}
	}
	return r.PostForm
}

func oauthError(w http.ResponseWriter, code string) {
	writeJSON(w, http.StatusOK, map[string]any{"error": code, "error_description": "fakegithub: " + code})
}

// accessToken is POST /login/oauth/access_token: a code or a refresh
// token becomes a new pair of tokens. Each is good once.
func (s *Server) accessToken(w http.ResponseWriter, r *http.Request) {
	form := tokenForm(r)
	s.mu.Lock()
	defer s.mu.Unlock()
	if form.Get("client_id") != s.users.clientID || form.Get("client_secret") != s.users.clientSecret {
		oauthError(w, ErrBadClient)
		return
	}
	var login string
	if form.Get("grant_type") == "refresh_token" {
		old := s.refreshableLocked(form.Get("refresh_token"))
		if old == nil {
			oauthError(w, ErrBadRefreshToken)
			return
		}
		old.dead = true
		login = old.login
		s.users.refreshes++
	} else {
		c, ok := s.users.codes[form.Get("code")]
		delete(s.users.codes, form.Get("code"))
		switch {
		case !ok, c.challenge != "" && c.challenge != challengeOf(form.Get("code_verifier")):
			oauthError(w, ErrBadCode)
			return
		case form.Get("redirect_uri") != "" && form.Get("redirect_uri") != c.redirectURI:
			oauthError(w, ErrRedirectURI)
			return
		}
		login = c.login
		s.users.exchanges++
	}
	now := time.Now()
	g := &grant{
		login: login, access: randomToken("ghu_"), refresh: randomToken("ghr_"),
		accessExpires: now.Add(s.users.accessTTL), refreshExpires: now.Add(s.users.refreshTTL),
	}
	s.users.grants = append(s.users.grants, g)
	writeJSON(w, http.StatusOK, map[string]any{
		"access_token": g.access, "expires_in": int(s.users.accessTTL.Seconds()),
		"refresh_token": g.refresh, "refresh_token_expires_in": int(s.users.refreshTTL.Seconds()),
		"token_type": "bearer", "scope": "",
	})
}

// challengeOf is the S256 challenge of a PKCE verifier.
func challengeOf(verifier string) string {
	sum := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

// refreshableLocked is the live grant a refresh token belongs to, or
// nil. s.mu is held.
func (s *Server) refreshableLocked(refresh string) *grant {
	for _, g := range s.users.grants {
		if g.refresh == refresh && refresh != "" {
			if g.dead || !time.Now().Before(g.refreshExpires) {
				return nil
			}
			return g
		}
	}
	return nil
}

// userLocked is the person behind r's user access token, or nil for a
// missing, replaced, revoked or expired one. s.mu is held.
func (s *Server) userLocked(r *http.Request) *Person {
	tok := bearer(r)
	for _, g := range s.users.grants {
		if g.access == tok && tok != "" {
			if g.dead || !time.Now().Before(g.accessExpires) {
				return nil
			}
			return s.personLocked(g.login)
		}
	}
	return nil
}

// serveUser serves the endpoints that take a user access token.
func (s *Server) serveUser(w http.ResponseWriter, r *http.Request, path string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.userLocked(r)
	if p == nil {
		badCredentials(w)
		return
	}
	installation, isRepos := cutPath(path, userInstallationsPath+"/", "/repositories")
	org, isMembership := strings.CutPrefix(path, userMembershipsPrefix)
	switch {
	case !isRead(r.Method):
		notFound(w)
	case path == userPath:
		writeJSON(w, http.StatusOK, map[string]any{
			keyLogin: p.Login, "id": p.ID, keyName: stringOrNil(p.Name), keyType: userType(p.User), "avatar_url": avatarURL(p.User),
		})
	case path == userInstallationsPath:
		s.userInstallationsLocked(w, r, p)
	case isRepos:
		s.userReposLocked(w, r, p, installation)
	case isMembership:
		s.membershipLocked(w, p, org)
	default:
		notFound(w)
	}
}

// userReposOfLocked is the repositories of an installation a person
// holds a role on. s.mu is held.
func (s *Server) userReposOfLocked(p *Person, installationID int64) []*Repo {
	var out []*Repo
	for i := range s.repos {
		repo := &s.repos[i]
		under := repo.InstallationID == 0 || repo.InstallationID == installationID
		if _, ok := p.Roles[repo.ID]; ok && under {
			out = append(out, repo)
		}
	}
	return out
}

// userInstallationsLocked lists the installations a person can reach: an
// installation on their own account, and any with a repository they hold
// a role on. s.mu is held.
func (s *Server) userInstallationsLocked(w http.ResponseWriter, r *http.Request, p *Person) {
	var mine []*Installation
	for i := range s.installations {
		in := &s.installations[i]
		if strings.EqualFold(in.Account, p.Login) || len(s.userReposOfLocked(p, in.ID)) > 0 {
			mine = append(mine, in)
		}
	}
	out := make([]map[string]any, 0, len(mine))
	for _, in := range pageOf(s, w, r, mine) {
		out = append(out, installationJSON(in, s.appIDOfLocked(in)))
	}
	writeJSON(w, http.StatusOK, map[string]any{keyTotalCount: len(mine), "installations": out})
}

// appIDOfLocked is the App an installation belongs to. s.mu is held.
func (s *Server) appIDOfLocked(in *Installation) int64 {
	if in.AppID != 0 {
		return in.AppID
	}
	return s.appID
}

// userReposLocked lists the repositories of an installation a person
// holds a role on, with what the role permits. s.mu is held.
func (s *Server) userReposLocked(w http.ResponseWriter, r *http.Request, p *Person, installation string) {
	id, err := strconv.ParseInt(installation, 10, 64)
	if err != nil || s.installationLocked(id) == nil {
		notFound(w)
		return
	}
	repos := s.userReposOfLocked(p, id)
	out := make([]map[string]any, 0, len(repos))
	for _, repo := range pageOf(s, w, r, repos) {
		j := repoJSON(repo)
		j["permissions"] = permissionsJSON(p.Roles[repo.ID])
		out = append(out, j)
	}
	writeJSON(w, http.StatusOK, map[string]any{keyTotalCount: len(repos), "repositories": out})
}

// permissionsJSON is a repository's permissions object for a role: the
// role and every one below it.
func permissionsJSON(role string) map[string]bool {
	held := slices.Index(roles, role)
	out := make(map[string]bool, len(roles))
	for i, name := range roles {
		out[name] = i <= held
	}
	return out
}

// membershipLocked answers whether a person is a member of an
// organisation. s.mu is held.
func (*Server) membershipLocked(w http.ResponseWriter, p *Person, org string) {
	i := slices.IndexFunc(p.Orgs, func(o string) bool { return strings.EqualFold(o, org) })
	if i < 0 {
		notFound(w)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		keyState: "active", "role": "member",
		"organization": map[string]any{keyLogin: p.Orgs[i]}, keyUser: userJSON(p.User),
	})
}
