// Package fakegithub is an in-process GitHub for lore's end-to-end tests.
//
// It serves the App endpoints (installations, token mint and revoke, hook
// deliveries and their redelivery), an installation's repository listing,
// /rate_limit, the REST listings of a pull request's comments, reviews and
// review comments, an organisation's teams and their members, and the
// GraphQL operations lore's read client sends (Thread, ThreadFiles, Pulls
// and UpdatedThreads). It also delivers signed webhooks, with builders for
// the payloads GitHub sends, and records what it was asked so a test can
// assert on it: mints, revokes, every request, and the writes among them.
// It serves the web flow a person signs in with (authorise, the code and
// refresh exchanges with PKCE and single-use tokens) and what a user
// access token reads: /user, the person's installations and the
// repositories of each with their permissions, an organisation
// membership, and a pull request's diff and files (a pull request marked
// DiffTooLarge is refused as GitHub refuses one over its limits). A user
// access token also writes: a review of a pull request and a comment on
// its conversation, which join the pull request and are listed by
// Written. The fake refuses every write by an installation token, as
// GitHub refuses lore's read-only ones. Its rate limits are numbers a test sets: they are
// reported, in /rate_limit, the X-RateLimit headers and GraphQL's
// rateLimit, and never enforced.
//
// It serves the path shape go-github uses for a base URL that is not
// api.github.com (/api/v3/... and /api/graphql) and the bare paths as
// well.
//
// Copied from boop's test/fakegithub and extended with pull request state,
// the REST listings, the GraphQL operations, hook redelivery and lore's
// webhook payloads. boop's config probing, tarball, Dependabot and pull
// request search are left behind.
package fakegithub

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// Account and actor types, as GitHub names them.
const (
	TypeUser         = "User"
	TypeOrganization = "Organization"
	TypeBot          = "Bot"
)

// Repository selections of an installation.
const (
	SelectionAll      = "all"
	SelectionSelected = "selected"
)

// Repo is one repository an installation can see.
type Repo struct {
	ID int64
	// Owner is the owning account's login, OwnerID its id and OwnerType
	// TypeUser or TypeOrganization; empty means an organisation.
	Owner     string
	OwnerID   int64
	OwnerType string
	Name      string
	Private   bool
	Archived  bool
	Fork      bool
	// DefaultBranch is the default branch's name.
	DefaultBranch string
	// InstallationID limits the repository to one installation; zero puts
	// it under every installation, which suits a test with only one.
	InstallationID int64
}

// FullName is "owner/name".
func (r *Repo) FullName() string { return r.Owner + "/" + r.Name }

// Installation is one installation of an App on an account.
type Installation struct {
	ID int64
	// Account is the login the App is installed on, AccountID its id and
	// AccountType TypeUser or TypeOrganization; empty means an
	// organisation.
	Account     string
	AccountID   int64
	AccountType string
	// AppID is the App installed; zero means the default App (SetAppID).
	AppID int64
	// RepositorySelection is SelectionAll or SelectionSelected; empty
	// means all.
	RepositorySelection string
	// SuspendedAt is nil unless the installation is suspended. A
	// suspended installation is listed, and minting its token answers 403.
	SuspendedAt *time.Time
}

// User is a GitHub account acting on a pull request.
type User struct {
	ID    int64
	Login string
	Name  string
	// Type is TypeUser or TypeBot; empty means a bot for a login ending
	// in "[bot]" and a user otherwise.
	Type string
}

// Mint is one recorded token mint.
type Mint struct {
	InstallationID int64
	// RepoIDs are the repositories the token was restricted to; empty
	// means all of the installation's.
	RepoIDs []int64
	// Permissions is the requested set; nil when the request named none.
	Permissions map[string]string
	Token       string
}

// sees reports whether the token can see repo: its installation's, and
// one of the repositories it was restricted to, if any.
func (m *Mint) sees(repo *Repo) bool {
	if repo.InstallationID != 0 && repo.InstallationID != m.InstallationID {
		return false
	}
	return len(m.RepoIDs) == 0 || slices.Contains(m.RepoIDs, repo.ID)
}

// Request is one request the fake received.
type Request struct {
	Method string
	// Path is GitHub's own path: without the /api/v3 prefix, and /graphql
	// for the GraphQL endpoint.
	Path string
}

// GitHub App permission levels, and the organisation permission the lore
// App holds.
const (
	permRead    = "read"
	permWrite   = "write"
	permMembers = "members"
)

// GrantedPermissions is the fake App's permission set by default: the
// lore App's (DESIGN-0001 § The GitHub App).
func GrantedPermissions() map[string]string {
	return map[string]string{
		"metadata":      permRead,
		"pull_requests": permWrite,
		keyIssues:       permWrite,
		"contents":      permRead,
		"checks":        permRead,
		"statuses":      permRead,
		permMembers:     permRead,
	}
}

// Rate is one /rate_limit resource.
type Rate struct {
	Limit     int
	Remaining int
	Reset     time.Time
}

// Rate-limit resources.
const (
	resourceCore    = "core"
	resourceGraphQL = "graphql"
	defaultLimit    = 5000
)

// SecondaryScope picks the requests a secondary rate limit answers.
type SecondaryScope int

const (
	// SecondaryGraphQL is every GraphQL operation (POST /graphql).
	SecondaryGraphQL SecondaryScope = iota
	// SecondaryRepos is the installation's repository listing.
	SecondaryRepos
	// SecondaryLaterPages is the repository listing past its first page.
	SecondaryLaterPages
	// SecondaryInstallations is the App's installation listing.
	SecondaryInstallations
	// SecondaryREST is every read under /repos/ and /orgs/.
	SecondaryREST
	// SecondaryWrites is every write by a person's token.
	SecondaryWrites
)

// SecondaryLimitDocURL is the documentation_url GitHub sends with a
// secondary rate limit; go-github recognises it by its suffix.
const SecondaryLimitDocURL = "https://docs.github.com/rest/overview/rate-limits-for-the-rest-api#about-secondary-rate-limits"

// SecondaryLimitMessage is GitHub's message for a secondary rate limit.
const SecondaryLimitMessage = "You have exceeded a secondary rate limit. Please wait a few minutes before you try again."

// WriteRefusedMessage is GitHub's message for a write the token's
// permissions do not allow.
const WriteRefusedMessage = "Resource not accessible by integration"

type secondaryLimit struct {
	times      int
	retryAfter time.Duration
}

// Paths the router and the write filter share.
const (
	graphqlPath       = "/graphql"
	tokenPath         = "/installation/token"
	installationsPath = "/app/installations"
	deliveriesPath    = "/app/hook/deliveries"
	reposPrefix       = "/repos/"
	orgsPrefix        = "/orgs/"
)

// Paging defaults, GitHub's.
const (
	defaultPerPage = 30
	maxPerPage     = 100
)

// Server is the fake GitHub. Fields are guarded by its lock; use the
// setters and getters while it serves. It is safe for concurrent use.
type Server struct {
	*httptest.Server
	// PEM is an App private key the fake accepts (it checks no
	// signature).
	PEM []byte

	// client sends webhook deliveries. It is the fake's own, because
	// closing an httptest server closes http.DefaultTransport's idle
	// connections under a parallel test.
	client *http.Client

	mu            sync.Mutex
	appID         int64
	webhookSecret string
	webhookURL    string
	apps          map[int64]App
	granted       map[string]string
	installations []Installation
	repos         []Repo
	teams         []Team
	pulls         map[pullKey]*PR
	issues        map[pullKey]*Issue
	rates         map[string]Rate
	installRates  map[int64]map[string]Rate
	tokenTTL      time.Duration
	revokeStatus  int
	failPages     map[int]int // page -> remaining 502s
	secondary     map[SecondaryScope]secondaryLimit
	filesPageSize int
	searchCap     int

	mints         []Mint
	revoked       map[string]bool
	revokes       []string
	pageRequests  []int
	rateReads     int
	requests      []Request
	writes        []Request
	written       []Written
	writeRefusals map[string]string
	wroteIDs      int64
	graphqlCalls  map[string]int
	graphqlTotal  int
	searchQueries []string
	deliveries    []sentDelivery

	users users
}

// NewFake returns a fake GitHub with one installation (id 1, on the
// organisation "acme") and healthy rate limits that is not serving yet:
// mount Handler on any server. The embedded httptest.Server is only set
// by New.
func NewFake() (*Server, error) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return nil, fmt.Errorf("fakegithub: generate key: %w", err)
	}
	reset := time.Now().Add(time.Hour).Truncate(time.Second)
	return &Server{
		PEM:           pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)}),
		client:        &http.Client{Transport: newTransport()},
		appID:         1,
		apps:          make(map[int64]App),
		granted:       GrantedPermissions(),
		installations: []Installation{{ID: 1, Account: "acme", AccountID: 1}},
		pulls:         make(map[pullKey]*PR),
		issues:        make(map[pullKey]*Issue),
		rates: map[string]Rate{
			resourceCore:    {Limit: defaultLimit, Remaining: defaultLimit, Reset: reset},
			resourceGraphQL: {Limit: defaultLimit, Remaining: defaultLimit, Reset: reset},
		},
		installRates:  make(map[int64]map[string]Rate),
		tokenTTL:      time.Hour,
		revokeStatus:  http.StatusNoContent,
		failPages:     make(map[int]int),
		secondary:     make(map[SecondaryScope]secondaryLimit),
		writeRefusals: make(map[string]string),
		filesPageSize: DefaultFilesPageSize,
		searchCap:     DefaultSearchCap,
		revoked:       make(map[string]bool),
		graphqlCalls:  make(map[string]int),
		users:         newUsers(),
	}, nil
}

// newTransport is a connection pool of the fake's own.
func newTransport() http.RoundTripper {
	if t, ok := http.DefaultTransport.(*http.Transport); ok {
		return t.Clone()
	}
	return http.DefaultTransport
}

// New starts a fake GitHub (see NewFake) on a local httptest server; it
// closes with the test.
func New(tb testing.TB) *Server {
	tb.Helper()
	s, err := NewFake()
	if err != nil {
		tb.Fatal(err)
	}
	s.Server = httptest.NewServer(s.Handler())
	tb.Cleanup(func() {
		s.Close()
		s.client.CloseIdleConnections()
	})
	return s
}

// Handler serves the fake's API.
func (s *Server) Handler() http.Handler { return http.HandlerFunc(s.serve) }

// BaseURL is the API base URL to configure as the App's endpoint.
func (s *Server) BaseURL() string { return s.URL + "/" }

// origin is the scheme and host the fake's absolute URLs start with: the
// httptest server's under New, else the request's own.
func (s *Server) origin(r *http.Request) string {
	if s.Server != nil {
		return s.URL
	}
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	return scheme + "://" + r.Host
}

// SetInstallations replaces the installations of every App. Tokens of an
// installation that is no longer listed stop working.
func (s *Server) SetInstallations(in ...Installation) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.installations = slices.Clone(in)
}

// DeleteInstallation deletes installation id: it leaves the App's
// listing, minting its token answers 404 and its tokens answer 401 from
// then on.
func (s *Server) DeleteInstallation(id int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.installations = slices.DeleteFunc(s.installations, func(in Installation) bool { return in.ID == id })
}

// SetRepos replaces the repositories.
func (s *Server) SetRepos(repos ...Repo) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.repos = slices.Clone(repos)
}

// SetRate replaces one rate-limit resource ("core" or "graphql"): what
// /rate_limit reports, what the X-RateLimit headers of every answer to an
// installation token say and, for graphql, what a GraphQL answer's
// rateLimit carries. The numbers are a test's to set: the fake neither
// counts requests against them nor refuses one when none are left.
func (s *Server) SetRate(resource string, r Rate) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.rates[resource] = r
}

// SetInstallationRate overrides one resource of /rate_limit for tokens
// of one installation; the others keep SetRate's.
func (s *Server) SetInstallationRate(installationID int64, resource string, r Rate) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.installRates[installationID] == nil {
		s.installRates[installationID] = map[string]Rate{}
	}
	s.installRates[installationID][resource] = r
}

// SetTokenTTL sets the expiry minted tokens report. The fake does not
// enforce it: an expired token keeps working.
func (s *Server) SetTokenTTL(d time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.tokenTTL = d
}

// SetGrantedPermissions replaces the App's permission set. A mint asking
// for more answers 422, as GitHub does; so does one asking for an
// organisation permission, such as members, on a personal account's
// installation.
func (s *Server) SetGrantedPermissions(perms map[string]string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.granted = maps.Clone(perms)
}

// SetRevokeStatus sets the status DELETE /installation/token answers.
// Anything but 204 leaves the token working.
func (s *Server) SetRevokeStatus(code int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.revokeStatus = code
}

// FailPage makes repository page n answer 502 the next times requests.
func (s *Server) FailPage(n, times int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.failPages[n] = times
}

// SetSecondaryLimit makes the next times requests in scope answer 403
// with GitHub's secondary-limit body and, when retryAfter is positive,
// Retry-After in whole seconds.
func (s *Server) SetSecondaryLimit(scope SecondaryScope, times int, retryAfter time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.secondary[scope] = secondaryLimit{times: times, retryAfter: retryAfter}
}

// secondaryLocked answers a request in scope with the secondary limit
// if one is pending; true when it did. The caller holds s.mu.
func (s *Server) secondaryLocked(w http.ResponseWriter, scope SecondaryScope) bool {
	l := s.secondary[scope]
	if l.times <= 0 {
		return false
	}
	l.times--
	s.secondary[scope] = l
	if l.retryAfter > 0 {
		w.Header().Set("Retry-After", strconv.Itoa(int(l.retryAfter.Seconds())))
	}
	body := message(SecondaryLimitMessage)
	body["documentation_url"] = SecondaryLimitDocURL
	writeJSON(w, http.StatusForbidden, body)
	return true
}

// Mints returns the recorded mints.
func (s *Server) Mints() []Mint {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.mints)
}

// Revokes returns the tokens that asked DELETE /installation/token to
// revoke them, whatever SetRevokeStatus had it answer.
func (s *Server) Revokes() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.revokes)
}

// PageRequests returns the repository page numbers requested, in order.
func (s *Server) PageRequests() []int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.pageRequests)
}

// RateReads returns how many /rate_limit reads arrived.
func (s *Server) RateReads() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.rateReads
}

// Requests returns every request the fake received, in order, whatever
// it answered.
func (s *Server) Requests() []Request {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.requests)
}

// Writes returns the requests that would change something on GitHub:
// every request whose method is not GET or HEAD, other than the token
// mint, the token revoke, a GraphQL query and a hook redelivery. A
// GraphQL mutation counts as a write. lore reads with installation
// tokens and must never write with one, so a test of a read path expects
// none.
func (s *Server) Writes() []Request {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.writes)
}

// apiPath is GitHub's own path for a request path: the GitHub Enterprise
// shape go-github uses loses its /api/v3 prefix and /api/graphql becomes
// /graphql.
func apiPath(p string) string {
	if p == "/api/graphql" {
		return graphqlPath
	}
	return strings.TrimPrefix(p, "/api/v3")
}

// cutPath is the single path segment between prefix and suffix.
func cutPath(path, prefix, suffix string) (string, bool) {
	rest, ok := strings.CutPrefix(path, prefix)
	if !ok {
		return "", false
	}
	mid, ok := strings.CutSuffix(rest, suffix)
	if !ok || mid == "" || strings.Contains(mid, "/") {
		return "", false
	}
	return mid, true
}

// mintID is the installation id of a token mint path.
func mintID(path string) (string, bool) {
	return cutPath(path, installationsPath+"/", "/access_tokens")
}

// attemptID is the delivery id of a hook redelivery path.
func attemptID(path string) (string, bool) {
	return cutPath(path, deliveriesPath+"/", "/attempts")
}

func isRead(method string) bool { return method == http.MethodGet || method == http.MethodHead }

// isWrite reports whether a request would change something on GitHub;
// see Writes.
func isWrite(method, path string) bool {
	if isRead(method) {
		return false
	}
	switch method {
	case http.MethodPost:
		_, mint := mintID(path)
		_, attempt := attemptID(path)
		return path != graphqlPath && path != AccessTokenPath && !mint && !attempt
	case http.MethodDelete:
		return path != tokenPath
	}
	return true
}

func (s *Server) serve(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Date", time.Now().UTC().Format(http.TimeFormat))
	path := apiPath(r.URL.Path)
	s.recordRequest(r.Method, path)
	switch {
	case strings.HasPrefix(path, "/app/"):
		s.serveApp(w, r, path)
	case path == graphqlPath && r.Method == http.MethodPost:
		s.graphql(w, r)
	case path == AuthorizePath && isRead(r.Method):
		s.authorize(w, r)
	case path == AccessTokenPath && r.Method == http.MethodPost:
		s.accessToken(w, r)
	case path == userPath || strings.HasPrefix(path, userPath+"/"):
		s.serveUser(w, r, path)
	default:
		s.serveInstallation(w, r, path)
	}
}

func (s *Server) recordRequest(method, path string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	req := Request{Method: method, Path: path}
	s.requests = append(s.requests, req)
	if isWrite(method, path) {
		s.writes = append(s.writes, req)
	}
}

// serveApp serves the /app endpoints, which take an App JWT.
func (s *Server) serveApp(w http.ResponseWriter, r *http.Request, path string) {
	appID, ok := s.appFor(r)
	if !ok {
		writeJSON(w, http.StatusUnauthorized, message(fmt.Sprintf(
			"fakegithub: the request carries no JWT of an App the fake serves (issuer %d); see SetAppID and AddApp", jwtIssuer(r))))
		return
	}
	mint, isMint := mintID(path)
	attempt, isAttempt := attemptID(path)
	delivery, isDelivery := cutPath(path, deliveriesPath+"/", "")
	get := isRead(r.Method)
	switch {
	case get && path == installationsPath:
		s.listInstallations(w, r, appID)
	case r.Method == http.MethodPost && isMint:
		s.mint(w, r, appID, mint)
	case get && path == deliveriesPath:
		s.listDeliveries(w, r, appID)
	case get && isDelivery:
		s.getDelivery(w, appID, delivery)
	case r.Method == http.MethodPost && isAttempt:
		s.redeliver(w, r, appID, attempt)
	default:
		notFound(w)
	}
}

// serveInstallation serves the REST endpoints that take an installation
// token.
func (s *Server) serveInstallation(w http.ResponseWriter, r *http.Request, path string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	tok, ok := s.tokenLocked(r)
	if !ok {
		s.servePersonLocked(w, r, path)
		return
	}
	s.rateHeadersLocked(w, tok, resourceCore)
	switch {
	case r.Method == http.MethodDelete && path == tokenPath:
		s.revokeLocked(w, tok.Token)
	case !isRead(r.Method):
		refuseWrite(w, path)
	case path == "/installation/repositories":
		s.listReposLocked(w, r, tok)
	case path == "/rate_limit":
		s.rateLimitLocked(w, tok)
	case strings.HasPrefix(path, reposPrefix):
		s.repoEntriesLocked(w, r, tok, strings.TrimPrefix(path, reposPrefix))
	case strings.HasPrefix(path, orgsPrefix):
		s.orgTeamsLocked(w, r, strings.TrimPrefix(path, orgsPrefix))
	default:
		notFound(w)
	}
}

// servePersonLocked serves what a person's token reads and writes under
// /repos/. Any other token, and any other path, is bad credentials: the
// rest of the REST API here takes an installation token.
func (s *Server) servePersonLocked(w http.ResponseWriter, r *http.Request, path string) {
	p := s.userLocked(r)
	rest, ok := strings.CutPrefix(path, reposPrefix)
	switch {
	case p == nil || !ok:
		badCredentials(w)
	case isRead(r.Method):
		s.userPullLocked(w, r, p, rest)
	default:
		s.userWriteLocked(w, r, p, rest)
	}
}

// refuseWrite answers a write: 403 under /repos/, as GitHub answers a
// token without the permission, and 404 elsewhere.
func refuseWrite(w http.ResponseWriter, path string) {
	if strings.HasPrefix(path, reposPrefix) {
		writeJSON(w, http.StatusForbidden, message(WriteRefusedMessage))
		return
	}
	notFound(w)
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
	}
}

// message is GitHub's error body.
func message(m string) map[string]any { return map[string]any{keyMessage: m} }

func notFound(w http.ResponseWriter) {
	writeJSON(w, http.StatusNotFound, message("Not Found"))
}

func badCredentials(w http.ResponseWriter) {
	writeJSON(w, http.StatusUnauthorized, message("Bad credentials"))
}

// queryInt is a positive integer query parameter, or def.
func queryInt(r *http.Request, name string, def int) int {
	n, err := strconv.Atoi(r.URL.Query().Get(name))
	if err != nil || n < 1 {
		return def
	}
	return n
}

// pageOf is the page of items r asks for with page and per_page. It sets
// the Link header when another page follows.
func pageOf[T any](s *Server, w http.ResponseWriter, r *http.Request, items []T) []T {
	page := queryInt(r, "page", 1)
	per := min(queryInt(r, "per_page", defaultPerPage), maxPerPage)
	lo := min((page-1)*per, len(items))
	hi := min(lo+per, len(items))
	if hi < len(items) {
		q := r.URL.Query()
		q.Set("page", strconv.Itoa(page+1))
		q.Set("per_page", strconv.Itoa(per))
		w.Header().Set("Link", fmt.Sprintf(`<%s%s?%s>; rel="next"`, s.origin(r), r.URL.Path, q.Encode()))
	}
	return items[lo:hi]
}

// bearer is the token r authenticates with.
func bearer(r *http.Request) string {
	auth := r.Header.Get("Authorization")
	return strings.TrimPrefix(strings.TrimPrefix(auth, "Bearer "), "token ")
}

// tokenLocked is the mint behind r's installation token. It is false for
// a missing or unknown token, a revoked one, and one whose installation
// is gone. s.mu is held.
func (s *Server) tokenLocked(r *http.Request) (*Mint, bool) {
	tok := bearer(r)
	if tok == "" || s.revoked[tok] {
		return nil, false
	}
	for i := range s.mints {
		m := &s.mints[i]
		if m.Token == tok {
			return m, s.installationLocked(m.InstallationID) != nil
		}
	}
	return nil, false
}

// installationLocked is the installation with id, or nil. s.mu is held.
func (s *Server) installationLocked(id int64) *Installation {
	for i := range s.installations {
		if s.installations[i].ID == id {
			return &s.installations[i]
		}
	}
	return nil
}

// appOfLocked is the App an installation belongs to. s.mu is held.
func (s *Server) appOfLocked(in *Installation) int64 {
	if in.AppID == 0 {
		return s.appID
	}
	return in.AppID
}

func (s *Server) listInstallations(w http.ResponseWriter, r *http.Request, appID int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.secondaryLocked(w, SecondaryInstallations) {
		return
	}
	out := make([]map[string]any, 0, len(s.installations))
	for i := range s.installations {
		if in := &s.installations[i]; s.appOfLocked(in) == appID {
			out = append(out, installationJSON(in, appID))
		}
	}
	writeJSON(w, http.StatusOK, pageOf(s, w, r, out))
}

func installationJSON(in *Installation, appID int64) map[string]any {
	typ := orDefault(in.AccountType, TypeOrganization)
	m := map[string]any{
		"id": in.ID, "app_id": appID, "target_type": typ,
		"account":              map[string]any{keyLogin: in.Account, "id": in.AccountID, keyType: typ},
		"repository_selection": orDefault(in.RepositorySelection, SelectionAll),
		"suspended_at":         timeOrNil(in.SuspendedAt),
	}
	return m
}

func orDefault(s, def string) string {
	if s == "" {
		return def
	}
	return s
}

// mintRequest is the access-token request body.
type mintRequest struct {
	RepositoryIDs []int64           `json:"repository_ids"`
	Permissions   map[string]string `json:"permissions"`
}

func (s *Server) mint(w http.ResponseWriter, r *http.Request, appID int64, id string) {
	instID, err := strconv.ParseInt(id, 10, 64)
	if err != nil {
		notFound(w)
		return
	}
	var body mintRequest
	if r.ContentLength != 0 {
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeJSON(w, http.StatusBadRequest, message(err.Error()))
			return
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	in := s.installationLocked(instID)
	if in == nil || s.appOfLocked(in) != appID {
		notFound(w)
		return
	}
	if code, refusal := s.refuseMintLocked(in, &body); code != 0 {
		writeJSON(w, code, refusal)
		return
	}
	tok := fmt.Sprintf("ghs_fake_%d_%d", instID, len(s.mints)+1)
	s.mints = append(s.mints, Mint{InstallationID: instID, RepoIDs: body.RepositoryIDs, Permissions: body.Permissions, Token: tok})
	granted := body.Permissions
	if granted == nil {
		granted = s.granted
	}
	selection := orDefault(in.RepositorySelection, SelectionAll)
	if len(body.RepositoryIDs) > 0 {
		selection = SelectionSelected
	}
	writeJSON(w, http.StatusCreated, map[string]any{
		"token":                tok,
		"expires_at":           formatTime(time.Now().Add(s.tokenTTL)),
		"permissions":          granted,
		"repository_selection": selection,
	})
}

// refuseMintLocked is the status and body refusing a mint, or 0: GitHub
// answers 403 for a suspended installation and 422 for a permission the
// installation lacks or a repository it cannot see. s.mu is held.
func (s *Server) refuseMintLocked(in *Installation, body *mintRequest) (int, map[string]any) {
	const docURL = "https://docs.github.com/rest/apps/apps#create-an-installation-access-token-for-an-app"
	if in.SuspendedAt != nil {
		return http.StatusForbidden, message("This installation has been suspended")
	}
	for _, name := range slices.Sorted(maps.Keys(body.Permissions)) {
		if !grants(s.grantedLocked(in, name), body.Permissions[name]) {
			return http.StatusUnprocessableEntity, map[string]any{
				keyMessage:          "The permissions requested are not granted to this installation.",
				"documentation_url": docURL,
				"permission":        name, // the fake names it; GitHub does not
			}
		}
	}
	whole := Mint{InstallationID: in.ID}
	for _, id := range body.RepositoryIDs {
		if repo := s.repoByIDLocked(id); repo == nil || !whole.sees(repo) {
			return http.StatusUnprocessableEntity, map[string]any{
				keyMessage:          "There is at least one repository that does not exist or is not accessible to the parent installation.",
				"documentation_url": docURL,
			}
		}
	}
	return 0, nil
}

// grantedLocked is the level of one permission an installation has: the
// App's, except that an installation on a personal account has none of
// the organisation permissions (INV-0001 Observation 4). s.mu is held.
func (s *Server) grantedLocked(in *Installation, name string) string {
	if in.AccountType == TypeUser && (name == permMembers || strings.HasPrefix(name, "organization_")) {
		return ""
	}
	return s.granted[name]
}

// grants reports whether a granted level covers the wanted one: write
// covers read.
func grants(granted, want string) bool {
	switch want {
	case permRead:
		return granted == permRead || granted == permWrite
	case permWrite:
		return granted == permWrite
	default:
		return false
	}
}

func (s *Server) revokeLocked(w http.ResponseWriter, tok string) {
	s.revokes = append(s.revokes, tok)
	if s.revokeStatus != http.StatusNoContent {
		writeJSON(w, s.revokeStatus, message("revoke failed"))
		return
	}
	s.revoked[tok] = true
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) listReposLocked(w http.ResponseWriter, r *http.Request, tok *Mint) {
	page := queryInt(r, "page", 1)
	s.pageRequests = append(s.pageRequests, page)
	if s.secondaryLocked(w, SecondaryRepos) || (page > 1 && s.secondaryLocked(w, SecondaryLaterPages)) {
		return
	}
	if s.failPages[page] > 0 {
		s.failPages[page]--
		writeJSON(w, http.StatusBadGateway, message("bad gateway"))
		return
	}
	repos := s.reposForLocked(tok)
	out := make([]map[string]any, 0, len(repos))
	for _, repo := range pageOf(s, w, r, repos) {
		out = append(out, repoJSON(repo))
	}
	writeJSON(w, http.StatusOK, map[string]any{keyTotalCount: len(repos), "repositories": out})
}

// reposForLocked is the repositories a token lists. s.mu is held.
func (s *Server) reposForLocked(tok *Mint) []*Repo {
	out := make([]*Repo, 0, len(s.repos))
	for i := range s.repos {
		if tok.sees(&s.repos[i]) {
			out = append(out, &s.repos[i])
		}
	}
	return out
}

// repoByIDLocked is the repository with id, or nil. s.mu is held.
func (s *Server) repoByIDLocked(id int64) *Repo {
	for i := range s.repos {
		if s.repos[i].ID == id {
			return &s.repos[i]
		}
	}
	return nil
}

// repoByNameLocked is the repository owner/name as a token sees it, or
// nil. GitHub matches logins and names without regard to case. s.mu is
// held.
func (s *Server) repoByNameLocked(tok *Mint, owner, name string) *Repo {
	for i := range s.repos {
		repo := &s.repos[i]
		if strings.EqualFold(repo.Owner, owner) && strings.EqualFold(repo.Name, name) && tok.sees(repo) {
			return repo
		}
	}
	return nil
}

// rateLocked is one rate-limit resource as an installation's tokens see
// it. s.mu is held.
func (s *Server) rateLocked(installationID int64, resource string) Rate {
	if r, ok := s.installRates[installationID][resource]; ok {
		return r
	}
	return s.rates[resource]
}

// rateHeadersLocked sets the X-RateLimit headers GitHub sends with every
// answer to a token: what is left of resource. s.mu is held.
func (s *Server) rateHeadersLocked(w http.ResponseWriter, tok *Mint, resource string) {
	rate := s.rateLocked(tok.InstallationID, resource)
	h := w.Header()
	h.Set("X-RateLimit-Limit", strconv.Itoa(rate.Limit))
	h.Set("X-RateLimit-Remaining", strconv.Itoa(rate.Remaining))
	h.Set("X-RateLimit-Used", strconv.Itoa(rate.Limit-rate.Remaining))
	h.Set("X-RateLimit-Reset", strconv.FormatInt(rate.Reset.Unix(), 10))
	h.Set("X-RateLimit-Resource", resource)
}

func (s *Server) rateLimitLocked(w http.ResponseWriter, tok *Mint) {
	s.rateReads++
	res := make(map[string]any, len(s.rates))
	for name := range s.rates {
		res[name] = rateJSON(s.rateLocked(tok.InstallationID, name))
	}
	for name, r := range s.installRates[tok.InstallationID] {
		res[name] = rateJSON(r)
	}
	writeJSON(w, http.StatusOK, map[string]any{"resources": res, "rate": res[resourceCore]})
}

func rateJSON(r Rate) map[string]any {
	return map[string]any{"limit": r.Limit, "remaining": r.Remaining, "used": r.Limit - r.Remaining, "reset": r.Reset.Unix()}
}
