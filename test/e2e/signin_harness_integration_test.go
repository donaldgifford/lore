//go:build integration

package e2e_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/time/rate"

	"github.com/donaldgifford/lore/internal/activities"
	loreapi "github.com/donaldgifford/lore/internal/api"
	"github.com/donaldgifford/lore/internal/api/gen"
	"github.com/donaldgifford/lore/internal/auth"
	"github.com/donaldgifford/lore/internal/config"
	"github.com/donaldgifford/lore/internal/github/act"
	"github.com/donaldgifford/lore/internal/github/user"
	"github.com/donaldgifford/lore/internal/ingest"
	"github.com/donaldgifford/lore/internal/platform/github"
	"github.com/donaldgifford/lore/internal/seal"
	"github.com/donaldgifford/lore/internal/search"
	"github.com/donaldgifford/lore/internal/search/searchtest"
	"github.com/donaldgifford/lore/internal/service"
	"github.com/donaldgifford/lore/internal/store"
	"github.com/donaldgifford/lore/internal/tokens"
	"github.com/donaldgifford/lore/internal/visibility"
	"github.com/donaldgifford/lore/internal/workflows"
	"github.com/donaldgifford/lore/test/fakegithub"
)

const (
	pkceVerifier = "a-pkce-verifier-of-at-least-forty-three-characters"
	callbackURL  = "https://lore.test/auth/github/callback"
)

// The sign-in fixture: api (private) and web (public) are in scope, and
// vault is a private repository only alice holds a role on.
var (
	carol = fakegithub.User{ID: 3, Login: "carol"}
	dave  = fakegithub.User{ID: 4, Login: "dave"}

	web = fakegithub.Repo{
		ID: 3, Owner: account, OwnerID: accountID, OwnerType: fakegithub.TypeOrganization, Name: "web", DefaultBranch: "main",
	}
	vault = fakegithub.Repo{
		ID: 4444444, Owner: account, OwnerID: accountID, OwnerType: fakegithub.TypeOrganization,
		Name: "vault-canary-7f3", Private: true, DefaultBranch: "main",
	}
)

const signInHCL = `
app "home" {
  app_id             = 1
  client_id          = %q
  endpoint           = %q
  private_key_file   = "/unused.pem"
  client_secret_file = %q
}

scope "acme" {
  app = "home"
}

admins {
  logins = ["alice"]
}

signin {
  logins = ["bob"]
  orgs   = ["partners"]
}

actions {
  review_footer = "<sub>Reviewed in [lore](https://lore.test/t/{owner}/{repo}/{number})</sub>"
}
`

// syncBuffer is a log sink several goroutines write to.
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

// signInStack is the api role's sign-in running against the fakes.
type signInStack struct {
	t        *testing.T
	gh       *fakegithub.Server
	cfg      *config.Config
	owner    *pgxpool.Pool
	apiPool  *pgxpool.Pool
	writer   *store.Writer
	accounts *store.Accounts
	oauth    *user.OAuth
	sealer   seal.Sealer
	source   *tokens.Source
	cache    *visibility.Cache
	url      string
	logs     *syncBuffer
	log      *slog.Logger
	sessions []string
	// now is the clock the inbox reads: fixed, so the same request
	// answers with the same bytes however long the test takes.
	now func() time.Time
	// auth resolves a session to the person, for tests that call a
	// service of their own.
	auth   *auth.Service
	reader *store.Reader
	// acted is what the API did after its actions, in place of the
	// worker and of time.
	acted *afterActions
	// indexer writes the search index as IndexBatch would, on a pair of
	// the stack's own in the shared Meilisearch.
	indexer *activities.Activities
	// search is the stack's Meilisearch client.
	search *search.Client
	// health is the api role's view of how lore is doing.
	health *store.Health
	// status is the API's status, refreshed when a test says.
	status *service.Status
}

// indexSuffixes numbers the stacks' pairs: stacks run in parallel on one
// Meilisearch.
var indexSuffixes atomic.Int64

// index writes every index row waiting, as IndexBatch would. call runs
// it first, so a search sees what the test has seeded.
func (s *signInStack) index() {
	s.t.Helper()
	for {
		res, err := s.indexer.WriteIndexBatch(s.t.Context())
		if err != nil {
			s.t.Fatalf("WriteIndexBatch() = %v", err)
		}
		if res.Claimed == 0 {
			return
		}
	}
}

// startIndex builds the stack's first pair, as the worker's watch would.
func (s *signInStack) startIndex(sc *search.Client) {
	s.t.Helper()
	ctx := s.t.Context()
	s.indexer = activities.New(&activities.Options{Store: s.writer, Search: sc, Logger: slog.New(slog.DiscardHandler)})
	suffix := fmt.Sprintf("e2e%d_%d", os.Getpid(), indexSuffixes.Add(1))
	if err := s.indexer.BeginReindex(ctx, suffix); err != nil {
		s.t.Fatalf("BeginReindex() = %v", err)
	}
	for in := (&workflows.ReindexInput{Suffix: suffix}); ; {
		page, err := s.indexer.ReindexPage(ctx, in)
		if err != nil {
			s.t.Fatalf("ReindexPage() = %v", err)
		}
		if page.Done {
			break
		}
		in.After = page.Next
	}
	if _, err := s.indexer.GoLiveIndex(ctx, suffix); err != nil {
		s.t.Fatalf("GoLiveIndex() = %v", err)
	}
}

// afterActions stands where the worker and the clock do for the API's
// actions: it records the threads the worker was asked to read and the
// pauses a request would have sat out.
type afterActions struct {
	mu     sync.Mutex
	hints  []store.ThreadRef
	pauses []time.Duration
}

func (a *afterActions) Acted(_ context.Context, ref store.ThreadRef) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.hints = append(a.hints, ref)
	return nil
}

func (a *afterActions) sleep(_ context.Context, d time.Duration) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.pauses = append(a.pauses, d)
	return nil
}

func (a *afterActions) seen() (hints []store.ThreadRef, pauses []time.Duration) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return slices.Clone(a.hints), slices.Clone(a.pauses)
}

// actions is what a Review needs to act, as the api role wires it.
func (s *signInStack) actions(enabled bool) service.ActionOptions {
	return service.ActionOptions{
		Enabled: enabled, Footer: s.cfg.Actions.ReviewFooter, Audit: store.NewAudit(s.apiPool),
		Actor: func(ctx context.Context, p *auth.Person, fn func(context.Context, *act.Client) error) error {
			return act.As(ctx, s.source, p, fn)
		},
		Hinter: s.acted, Sleep: s.acted.sleep, Logger: s.log,
	}
}

func startSignIn(t *testing.T) *signInStack {
	t.Helper()
	ctx := t.Context()
	s := &signInStack{t: t, logs: new(syncBuffer)}
	started := time.Now().UTC().Truncate(time.Second)
	s.now = func() time.Time { return started }
	s.log = slog.New(slog.NewJSONHandler(s.logs, &slog.HandlerOptions{Level: slog.LevelDebug}))

	database := postgres.Database(t)
	if _, err := store.Migrate(ctx, database.OwnerDSN(), slog.New(slog.NewTextHandler(io.Discard, nil))); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	open := func(dsn string, open func(ctx context.Context, dsn string) (*pgxpool.Pool, error)) *pgxpool.Pool {
		pool, err := open(ctx, dsn)
		if err != nil {
			t.Fatalf("open store: %v", err)
		}
		t.Cleanup(pool.Close)
		return pool
	}
	writerPool := open(database.WriterDSN(), store.Open)
	s.apiPool = open(database.APIDSN(), store.OpenAPI)
	s.owner = open(database.OwnerDSN(), func(ctx context.Context, dsn string) (*pgxpool.Pool, error) { return pgxpool.New(ctx, dsn) })
	s.writer = store.NewWriter(writerPool, store.WithIndex())
	sc := search.New(startMeili(t).URL, searchtest.MasterKey, nil)
	s.search = sc
	s.startIndex(sc)

	s.gh = fakegithub.New(t)
	s.gh.SetInstallations(installation)
	s.gh.SetRepos(api, web, vault)
	s.gh.SetPeople(
		fakegithub.Person{User: alice, Roles: map[int64]string{api.ID: fakegithub.RolePush, vault.ID: fakegithub.RoleAdmin}},
		fakegithub.Person{User: bob, Roles: map[int64]string{api.ID: fakegithub.RolePull}},
		fakegithub.Person{User: carol, Roles: map[int64]string{api.ID: fakegithub.RolePull}},
		fakegithub.Person{User: dave, Orgs: []string{"partners"}},
	)

	clientID, clientSecret := s.gh.OAuthClient()
	dir := t.TempDir()
	secretFile := filepath.Join(dir, "client-secret")
	if err := os.WriteFile(secretFile, []byte(clientSecret), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, diags := config.Parse("lore.hcl", fmt.Appendf(nil, signInHCL, clientID, s.gh.BaseURL(), secretFile))
	if diags.HasErrors() {
		t.Fatalf("config: %v", diags.Diagnostics)
	}
	s.cfg = cfg

	var err error
	if s.oauth, err = user.NewOAuth(clientID, clientSecret, s.gh.BaseURL()); err != nil {
		t.Fatal(err)
	}
	if s.sealer, err = seal.NewLocal(bytes.Repeat([]byte{9}, seal.LocalKeySize)); err != nil {
		t.Fatal(err)
	}
	s.accounts = store.NewAccounts(s.apiPool)
	s.source = s.newSource(s.accounts, time.Now)
	gate := auth.NewGate(cfg)
	s.cache = visibility.New(&visibility.Options{
		Store: s.accounts, Sets: store.NewReader(s.apiPool), Tokens: s.source,
		MaxAge: cfg.Visibility.MaxAge, Admit: gate.Recheck, Logger: s.log,
	})
	t.Cleanup(s.cache.Close)
	svc := auth.New(&auth.Options{
		Config: cfg, OAuth: s.oauth, Accounts: s.accounts, Tokens: s.source, Visibility: s.cache,
		Endpoint: s.gh.BaseURL(), ClientOptions: fastClient(), Logger: s.log,
	})
	reader := store.NewReader(s.apiPool)
	s.auth, s.reader, s.acted = svc, reader, new(afterActions)
	s.health = store.NewHealth(s.apiPool)
	s.status = service.NewStatus(&service.StatusOptions{Reader: s.health, SearchEnabled: true, Now: s.now, Logger: s.log})
	srv := httptest.NewServer(loreapi.NewServer(&loreapi.Options{
		Auth: svc, Inbox: service.NewInbox(reader, s.now),
		Review: service.NewReview(&service.ReviewOptions{
			Reader: reader, State: store.NewReviews(s.apiPool), Tokens: s.source, Now: s.now, Actions: s.actions(true),
		}),
		Threads: service.NewThreads(&service.ThreadsOptions{Reader: reader, BodiesStored: true}),
		Search:  service.NewSearch(&service.SearchOptions{Reader: reader, Index: s.health, Engine: sc, Timeout: 10 * time.Second}),
		Status:  s.status,
		Logger:  s.log,
	}).Handler())
	t.Cleanup(srv.Close)
	s.url = srv.URL + loreapi.BasePath

	s.seed(&api, &web)
	s.status.Refresh(ctx)
	return s
}

func fastClient() []github.ClientOption {
	return []github.ClientOption{github.WithRateLimit(rate.Inf, 1)}
}

// newSource is a token source on its own store and clock, as another
// replica would have.
func (s *signInStack) newSource(st tokens.Store, now func() time.Time) *tokens.Source {
	return tokens.New(&tokens.Options{
		Store: st, Sealer: s.sealer, OAuth: s.oauth, App: appName, Endpoint: s.gh.BaseURL(),
		ClientOptions: fastClient(), Logger: s.log, Now: now,
	})
}

// seed records repositories as in scope, the way a reconciliation does.
func (s *signInStack) seed(repos ...*fakegithub.Repo) {
	s.t.Helper()
	for _, r := range repos {
		_, err := s.writer.AppendAndApply(s.t.Context(), store.Event{
			Key: fmt.Sprintf("seed:repo:%d", r.ID), Source: store.SourceSync, InstallationID: installation.ID, ObservedAt: time.Now(),
			Mutation: &store.RepoUpserted{Repo: store.Repo{
				ID: r.ID, Owner: store.User{ID: r.OwnerID, Login: r.Owner, Type: r.OwnerType}, Name: r.Name,
				InstallationID: installation.ID, Private: r.Private, DefaultBranch: r.DefaultBranch, InScope: true,
			}},
		})
		if err != nil {
			s.t.Fatalf("seed %s: %v", r.Name, err)
		}
	}
}

// answer is one answer of the API.
type answer struct {
	status int
	header http.Header
	body   []byte
}

func (s *signInStack) call(method, path, session string, body any) answer {
	s.t.Helper()
	s.index()
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			s.t.Fatal(err)
		}
		reader = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(s.t.Context(), method, s.url+path, reader)
	if err != nil {
		s.t.Fatal(err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if session != "" {
		req.Header.Set("Authorization", "Bearer "+session)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		s.t.Fatalf("%s %s: %v", method, path, err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		s.t.Fatal(err)
	}
	return answer{status: resp.StatusCode, header: resp.Header, body: raw}
}

// authorize is the browser's half of a sign-in as login: it returns the
// code GitHub sent back.
func (s *signInStack) authorize(login string) string {
	s.t.Helper()
	s.gh.SignIn(login)
	sum := sha256.Sum256([]byte(pkceVerifier))
	q := url.Values{
		"client_id": {s.oauth.ClientID()}, "redirect_uri": {callbackURL}, "state": {"state"},
		"code_challenge": {base64.RawURLEncoding.EncodeToString(sum[:])}, "code_challenge_method": {"S256"},
	}
	return s.gh.Authorize(s.t, s.oauth.AuthorizeURL()+"?"+q.Encode()).Query().Get("code")
}

// createSession finishes a sign-in with a code.
func (s *signInStack) createSession(code string) answer {
	s.t.Helper()
	return s.call(http.MethodPost, "/session", "", map[string]string{
		"code": code, "code_verifier": pkceVerifier, "redirect_uri": callbackURL, "user_agent": "e2e",
	})
}

// signIn signs login in and returns the session id.
func (s *signInStack) signIn(login string) string {
	s.t.Helper()
	a := s.createSession(s.authorize(login))
	if a.status != http.StatusCreated {
		s.t.Fatalf("sign in as %s = %d %s, want 201", login, a.status, a.body)
	}
	var sess gen.Session
	if err := json.Unmarshal(a.body, &sess); err != nil {
		s.t.Fatal(err)
	}
	s.sessions = append(s.sessions, sess.SessionId)
	return sess.SessionId
}

// me reads GET /me, which resolves what the person may see.
func (s *signInStack) me(session string) (gen.Me, int) {
	s.t.Helper()
	a := s.call(http.MethodGet, "/me", session, nil)
	var out gen.Me
	if a.status == http.StatusOK {
		if err := json.Unmarshal(a.body, &out); err != nil {
			s.t.Fatal(err)
		}
	}
	return out, a.status
}

// visible is how many repositories GET /me says the person sees.
func (s *signInStack) visible(session string) int {
	s.t.Helper()
	out, status := s.me(session)
	if status != http.StatusOK || out.VisibleRepositories == nil {
		s.t.Fatalf("GET /me = %d, want 200 with a count", status)
	}
	return *out.VisibleRepositories
}

// rows counts the rows of a table that belong to a person.
func (s *signInStack) rows(table string, userID int64) int {
	s.t.Helper()
	var n int
	column := "user_id"
	if table == "users" {
		column = "id"
	}
	if err := s.owner.QueryRow(s.t.Context(), "SELECT count(*) FROM "+table+" WHERE "+column+" = $1", userID).Scan(&n); err != nil {
		s.t.Fatalf("count %s: %v", table, err)
	}
	return n
}

// deliver records a webhook payload the way ingest does: translated,
// then appended with what it does to access.
func (s *signInStack) deliver(event string, payload map[string]any) {
	s.t.Helper()
	body, err := json.Marshal(payload)
	if err != nil {
		s.t.Fatal(err)
	}
	meta := &ingest.Meta{GUID: fmt.Sprintf("guid-%d", time.Now().UnixNano()), Event: event, App: appName, ReceivedAt: time.Now()}
	tr, err := ingest.NewTranslator(s.cfg).Translate(meta, body)
	if err != nil {
		s.t.Fatalf("translate %s: %v", event, err)
	}
	d := store.Delivery{
		GUID: meta.GUID, Event: event, Action: tr.Action, App: appName, InstallationID: tr.InstallationID, RepoID: tr.RepoID,
		ReceivedAt: meta.ReceivedAt, Payload: body, Outbox: tr.Outbox, Access: tr.Access,
	}
	if _, err := s.writer.AppendDelivery(s.t.Context(), &d, tr.Events...); err != nil {
		s.t.Fatalf("append %s: %v", event, err)
	}
}

// secrets is everything that must never be written down: every token
// GitHub issued, the client secret and every session id.
func (s *signInStack) secrets() []string {
	_, clientSecret := s.gh.OAuthClient()
	out := []string{clientSecret, pkceVerifier}
	for _, p := range []string{"alice", "bob", "carol", "dave"} {
		out = append(out, s.gh.UserTokens(p)...)
	}
	return append(out, s.sessions...)
}

func containsAny(text string, needles []string) (string, bool) {
	for _, n := range needles {
		if n != "" && strings.Contains(text, n) {
			return n, true
		}
	}
	return "", false
}
