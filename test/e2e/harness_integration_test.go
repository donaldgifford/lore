//go:build integration

package e2e_test

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	enumspb "go.temporal.io/api/enums/v1"
	"go.temporal.io/api/serviceerror"
	"go.temporal.io/sdk/client"

	"github.com/donaldgifford/lore/internal/config"
	"github.com/donaldgifford/lore/internal/dispatch"
	"github.com/donaldgifford/lore/internal/ingest"
	"github.com/donaldgifford/lore/internal/observability"
	"github.com/donaldgifford/lore/internal/search"
	"github.com/donaldgifford/lore/internal/search/searchtest"
	"github.com/donaldgifford/lore/internal/store"
	"github.com/donaldgifford/lore/internal/store/storetest"
	"github.com/donaldgifford/lore/internal/temporal"
	"github.com/donaldgifford/lore/internal/temporal/temporaltest"
	"github.com/donaldgifford/lore/internal/worker"
	"github.com/donaldgifford/lore/internal/workflows"
	"github.com/donaldgifford/lore/test/fakegithub"
)

var postgres *storetest.Server

// meili is the Meilisearch a stack with search shares, started by the
// first such stack. The stacks name their pairs by the second they
// begin, so only one test runs with search.
var (
	meili     *searchtest.Server
	meiliOnce sync.Once
	meiliErr  error
)

// startMeili starts the shared Meilisearch on first use.
func startMeili(t *testing.T) *searchtest.Server {
	t.Helper()
	meiliOnce.Do(func() { meili, meiliErr = searchtest.Start(context.Background()) })
	if meiliErr != nil {
		t.Fatalf("start Meilisearch: %v", meiliErr)
	}
	return meili
}

func TestMain(m *testing.M) {
	os.Exit(run(m))
}

func run(m *testing.M) int {
	ctx := context.Background()
	srv, err := storetest.Start(ctx)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	defer func() {
		if err := srv.Stop(ctx); err != nil {
			fmt.Fprintln(os.Stderr, err)
		}
	}()
	postgres = srv
	defer func() {
		if meili != nil {
			if err := meili.Stop(ctx); err != nil {
				fmt.Fprintln(os.Stderr, err)
			}
		}
	}()
	return m.Run()
}

const (
	appName       = "home"
	webhookSecret = "it's a secret to everybody"
	account       = "acme"
	accountID     = 9000
	// waitFor bounds every wait for the stack to get somewhere.
	waitFor = 90 * time.Second
)

// The fixture: one organisation's installation with a repository in
// scope and one the scope block leaves out.
var (
	alice = fakegithub.User{ID: 1, Login: "alice"}
	bob   = fakegithub.User{ID: 2, Login: "bob"}

	installation = fakegithub.Installation{
		ID: 100, Account: account, AccountID: accountID, AccountType: fakegithub.TypeOrganization,
	}
	api = fakegithub.Repo{
		ID: 1, Owner: account, OwnerID: accountID, OwnerType: fakegithub.TypeOrganization,
		Name: "api", Private: true, DefaultBranch: "main",
	}
	scratch = fakegithub.Repo{
		ID: 2, Owner: account, OwnerID: accountID, OwnerType: fakegithub.TypeOrganization,
		Name: "scratch-pad", DefaultBranch: "main",
	}
)

const loreHCL = `
app "home" {
  app_id              = 1
  endpoint            = %q
  private_key_file    = %q
  webhook_secret_file = %q
}

scope "acme" {
  app     = "home"
  exclude = ["scratch*"]
}

sync {
  debounce = "1s"
}
`

const searchHCL = `
search {
  url             = %q
  search_key_file = %q
  index_key_file  = %q
}
`

// stack is lore running against the fakes.
type stack struct {
	t      *testing.T
	gh     *fakegithub.Server
	cfg    *config.Config
	db     *pgxpool.Pool
	tc     client.Client
	queue  string
	hook   string
	writer *store.Writer
	// search is the index's client, in a stack with search.
	search *search.Client
}

// start runs ingest, the dispatcher and the worker until the test ends.
func start(t *testing.T) *stack {
	t.Helper()
	return launch(t, false)
}

// startSearch is start with a search block: the writer queues index
// rows, the worker writes them to Meilisearch, and the index watch makes
// the first pair.
func startSearch(t *testing.T) *stack {
	t.Helper()
	return launch(t, true)
}

func launch(t *testing.T, withSearch bool) *stack {
	t.Helper()
	ctx := t.Context()
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))

	database := postgres.Database(t)
	if _, err := store.Migrate(ctx, database.OwnerDSN(), quiet); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	pool, err := store.Open(ctx, database.WriterDSN())
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(pool.Close)
	// Assertions read as the owner, which may read everything.
	owner, err := pgxpool.New(ctx, database.OwnerDSN())
	if err != nil {
		t.Fatalf("open store as owner: %v", err)
	}
	t.Cleanup(owner.Close)

	srv := temporaltest.Start(t)
	gh := fakegithub.New(t)
	gh.SetWebhookSecret(webhookSecret)

	dir := t.TempDir()
	key, secret := filepath.Join(dir, "app.pem"), filepath.Join(dir, "webhook-secret")
	writeFile(t, key, gh.PEM)
	writeFile(t, secret, []byte(webhookSecret))
	hcl := fmt.Appendf(nil, loreHCL, gh.BaseURL(), key, secret)
	if withSearch {
		meiliKey := filepath.Join(dir, "meili-key")
		writeFile(t, meiliKey, []byte(searchtest.MasterKey))
		hcl = fmt.Appendf(hcl, searchHCL, startMeili(t).URL, meiliKey, meiliKey)
	}
	cfg, diags := config.Parse("lore.hcl", hcl)
	if diags.HasErrors() {
		t.Fatalf("config: %v", diags.Diagnostics)
	}

	var writerOpts []store.WriterOption
	var sc *search.Client
	if withSearch {
		writerOpts = append(writerOpts, store.WithIndex())
		sc = search.New(cfg.Search.URL, searchtest.MasterKey, nil)
	}
	writer := store.NewWriter(pool, writerOpts...)
	starter := &dispatch.Starter{Client: srv.Client, TaskQueue: srv.Config.TaskQueue, Debounce: cfg.Sync.Debounce}
	dispatcher := dispatch.NewDispatcher(writer, starter, quiet, 100*time.Millisecond)
	secrets, err := ingest.ReadSecrets(cfg)
	if err != nil {
		t.Fatalf("read webhook secrets: %v", err)
	}
	mux := http.NewServeMux()
	mux.Handle(ingest.Path, observability.ServerSpans(ingest.Path, ingest.NewHandler(&ingest.Options{
		Config: cfg, Secrets: secrets, Store: writer, Logger: quiet, Wake: dispatcher.Wake,
	})))
	hook := httptest.NewServer(mux)
	t.Cleanup(hook.Close)
	gh.SetWebhookURL(hook.URL + ingest.Path)

	wopts := &worker.Options{
		Config:   cfg,
		Temporal: srv.Client,
		Worker:   temporal.WorkerConfig{TaskQueue: srv.Config.TaskQueue, ActivityConcurrency: 16, BuildID: "e2e"},
		Store:    writer,
		Logger:   quiet,
	}
	if sc != nil {
		wopts.Search = sc
	}
	w := worker.New(wopts)
	runCtx, stop := context.WithCancel(context.WithoutCancel(ctx))
	var wg sync.WaitGroup
	failed := make(chan error, 2)
	wg.Go(func() { failed <- dispatcher.Run(runCtx) })
	wg.Go(func() { failed <- w.Run(runCtx) })
	if sc != nil {
		wg.Go(func() { _ = worker.WatchIndex(runCtx, writer, sc, starter, nil, quiet) })
	}
	t.Cleanup(func() {
		stop()
		wg.Wait()
	})

	s := &stack{
		t: t, gh: gh, cfg: cfg, db: owner, tc: srv.Client, queue: srv.Config.TaskQueue,
		hook: hook.URL + ingest.Path, writer: writer, search: sc,
	}
	s.eventually("the worker to start", func() bool {
		select {
		case err := <-failed:
			t.Fatalf("stack stopped early: %v", err)
		default:
		}
		return w.Started()
	})
	return s
}

func writeFile(t *testing.T, path string, content []byte) {
	t.Helper()
	if err := os.WriteFile(path, content, 0o600); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

// eventually waits for ok to hold.
func (s *stack) eventually(what string, ok func() bool) {
	s.t.Helper()
	deadline := time.Now().Add(waitFor)
	for !ok() {
		if time.Now().After(deadline) {
			s.t.Fatalf("timed out after %v waiting for %s", waitFor, what)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// deliver sends a webhook to ingest the way GitHub would and returns
// what ingest answered.
func (s *stack) deliver(event string, payload any, opts ...fakegithub.DeliverOption) int {
	s.t.Helper()
	return s.gh.Deliver(s.t, s.hook, event, payload, opts...).StatusCode
}

// accepted delivers a webhook and fails the test unless ingest took it.
func (s *stack) accepted(event string, payload any, opts ...fakegithub.DeliverOption) {
	s.t.Helper()
	if got := s.deliver(event, payload, opts...); got != http.StatusAccepted {
		s.t.Fatalf("deliver %s: status %d, want %d", event, got, http.StatusAccepted)
	}
}

// query reads one value from the store.
func query[T any](s *stack, sql string, args ...any) T {
	s.t.Helper()
	var v T
	if err := s.db.QueryRow(s.t.Context(), sql, args...).Scan(&v); err != nil {
		s.t.Fatalf("query %q: %v", sql, err)
	}
	return v
}

// count is query for a count(*).
func (s *stack) count(sql string, args ...any) int {
	s.t.Helper()
	return int(query[int64](s, sql, args...))
}

// settled reports whether nothing is in flight for a thread: the outbox
// is empty and its SyncThread is not running.
func (s *stack) settled(repoID int64, number int) bool {
	s.t.Helper()
	if s.count(`SELECT count(*) FROM outbox WHERE done_at IS NULL`) > 0 {
		return false
	}
	desc, err := s.tc.DescribeWorkflowExecution(s.t.Context(), workflows.SyncThreadID(repoID, number), "")
	var notFound *serviceerror.NotFound
	switch {
	case asError(err, &notFound):
		return true
	case err != nil:
		s.t.Fatalf("describe sync of %d/%d: %v", repoID, number, err)
	}
	return desc.WorkflowExecutionInfo.Status != enumspb.WORKFLOW_EXECUTION_STATUS_RUNNING
}

// install puts the fixture on the fake GitHub, tells lore the App was
// installed, and waits for the backfill of the repository in scope.
func (s *stack) install(prs ...fakegithub.PR) {
	s.t.Helper()
	s.gh.SetInstallations(installation)
	s.gh.SetRepos(api, scratch)
	s.gh.SetPulls(prs...)
	s.accepted("installation", fakegithub.InstallationEvent("created", &installation, alice, api, scratch))
	s.eventually("the backfill of acme/api", func() bool {
		return s.count(`SELECT count(*) FROM repo_sync
			WHERE repo_id = $1 AND backfill_state = 'done' AND issues_state = 'done'`, api.ID) == 1
	})
}
