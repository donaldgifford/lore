//go:build integration

package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/donaldgifford/lore/internal/store"
	"github.com/donaldgifford/lore/internal/store/storetest"
)

var postgres *storetest.Server

func TestMain(m *testing.M) {
	os.Exit(runWithPostgres(m))
}

func runWithPostgres(m *testing.M) int {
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
	return m.Run()
}

// adminStack is a migrated store with an installation, acme/api and one
// pull request in it, and a lore.hcl naming the DSN files a pod of each role would hold.
type adminStack struct {
	t      *testing.T
	config string
	writer *store.Writer
	api    *pgxpool.Pool
}

const (
	adminRepoID       = 1
	adminInstallation = 100
)

func startAdmin(t *testing.T) *adminStack {
	t.Helper()
	ctx := t.Context()
	database := postgres.Database(t)
	if _, err := store.Migrate(ctx, database.OwnerDSN(), slog.New(slog.NewTextHandler(io.Discard, nil))); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	dir := t.TempDir()
	file := func(name, content string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	cfg := file("lore.hcl", fmt.Sprintf(`
app "home" {
  app_id           = 1
  private_key_file = "/k.pem"
}

store {
  writer_dsn_file = %q
  api_dsn_file    = %q
}
`, file("writer-dsn", database.WriterDSN()), file("api-dsn", database.APIDSN())))

	writerPool, err := store.Open(ctx, database.WriterDSN())
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(writerPool.Close)
	apiPool, err := store.OpenAPI(ctx, database.APIDSN())
	if err != nil {
		t.Fatalf("open store as the api role: %v", err)
	}
	t.Cleanup(apiPool.Close)

	s := &adminStack{t: t, config: cfg, writer: store.NewWriter(writerPool), api: apiPool}
	at := time.Now().UTC().Add(-time.Hour).Truncate(time.Second)
	owner := store.User{ID: 9000, Login: "acme", Type: "Organization"}
	author := store.User{ID: 1, Login: "alice", Type: "User"}
	_, err = s.writer.AppendAndApply(ctx,
		store.Event{
			Key: "seed:installation", Source: store.SourceSync, InstallationID: adminInstallation, ObservedAt: at,
			Mutation: &store.InstallationUpserted{Installation: store.Installation{
				ID: adminInstallation, App: "home", Account: owner, RepositorySelection: "all",
			}},
		},
		store.Event{
			Key: "seed:repo", Source: store.SourceSync, InstallationID: adminInstallation, ObservedAt: at,
			Mutation: &store.RepoUpserted{Repo: store.Repo{
				ID: adminRepoID, Owner: owner, Name: "api", InstallationID: adminInstallation, DefaultBranch: "main", InScope: true,
			}},
		},
		store.Event{
			Key: "seed:thread", Source: store.SourceSync, InstallationID: adminInstallation, ObservedAt: at,
			Mutation: &store.ThreadSynced{Thread: store.Thread{
				RepoID: adminRepoID, Number: 7, Title: "Change", State: store.StateOpen, Author: &author,
				BaseRef: "main", BaseSHA: "b", HeadRef: "h", HeadSHA: "c", CreatedAt: at, UpdatedAt: at,
			}},
		},
	)
	if err != nil {
		t.Fatalf("seed: %v", err)
	}
	return s
}

// admin runs `lore admin` with the stack's config.
func (s *adminStack) admin(verb string, args ...string) (code int, stdout, stderr string) {
	s.t.Helper()
	var out, errs bytes.Buffer
	code = run(append([]string{cmdAdmin, verb, "--config", s.config}, args...), &out, &errs)
	return code, out.String(), errs.String()
}

func TestAdminRebuild(t *testing.T) {
	s := startAdmin(t)
	code, stdout, stderr := s.admin(adminRebuild)
	if code != exitOK || !strings.Contains(stdout, "rebuilt the projections from 3 events") {
		t.Fatalf("lore admin rebuild = %d, stdout %q, stderr %q; want 0 and the three events replayed", code, stdout, stderr)
	}
	repos, err := s.writer.InstallationRepos(t.Context(), adminInstallation)
	if err != nil || len(repos) != 1 || repos[0].Name != "api" {
		t.Errorf("after the rebuild InstallationRepos() = %v, %v; want acme/api back", repos, err)
	}
}

func TestAdminResetBackfill(t *testing.T) {
	s := startAdmin(t)
	ctx := t.Context()
	if err := s.writer.SaveRepoSync(ctx, adminRepoID, store.RepoSync{State: store.BackfillDone, Cursor: "end"}); err != nil {
		t.Fatal(err)
	}

	if _, _, err := resetBackfill(ctx, s.writer, "acme/nope"); !errors.Is(err, errNoSuchRepo) {
		t.Errorf(`resetBackfill("acme/nope") = %v, want errNoSuchRepo`, err)
	}
	for _, name := range []string{"api", "/api", "acme/", "acme/api/extra"} {
		if _, _, err := resetBackfill(ctx, s.writer, name); err == nil || errors.Is(err, errNoSuchRepo) {
			t.Errorf("resetBackfill(%q) = %v, want it refused as no owner/repo name", name, err)
		}
	}
	if got, err := s.writer.RepoSync(ctx, adminRepoID); err != nil || got.State != store.BackfillDone {
		t.Fatalf("RepoSync() = %+v, %v; want the finished backfill untouched by what was refused", got, err)
	}

	repoID, installationID, err := resetBackfill(ctx, s.writer, "ACME/api")
	if err != nil || repoID != adminRepoID || installationID != adminInstallation {
		t.Fatalf(`resetBackfill("ACME/api") = %d, %d, %v; want %d, %d`, repoID, installationID, err, adminRepoID, adminInstallation)
	}
	got, err := s.writer.RepoSync(ctx, adminRepoID)
	if err != nil || got.State != store.BackfillPending || got.Cursor != "" {
		t.Errorf("RepoSync() = %+v, %v; want a backfill not begun", got, err)
	}
}

func TestAdminResyncNeedsTemporalBeforeItChangesAnything(t *testing.T) {
	s := startAdmin(t)
	ctx := t.Context()
	if err := s.writer.SaveRepoSync(ctx, adminRepoID, store.RepoSync{State: store.BackfillDone, Cursor: "end"}); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TEMPORAL_ADDRESS", "")
	code, _, stderr := s.admin(adminResync, "acme/api")
	if code != exitInvalid || !strings.Contains(stderr, "TEMPORAL_ADDRESS is required") {
		t.Fatalf("lore admin resync with no Temporal = %d, stderr %q; want 1 and the reason", code, stderr)
	}
	if got, err := s.writer.RepoSync(ctx, adminRepoID); err != nil || got.State != store.BackfillDone {
		t.Errorf("RepoSync() = %+v, %v; want the finished backfill untouched", got, err)
	}
}

func TestAdminRevoke(t *testing.T) {
	s := startAdmin(t)
	ctx := t.Context()
	accounts := store.NewAccounts(s.api)
	now := time.Now().UTC().Truncate(time.Second)
	for _, u := range []store.User{{ID: 2, Login: "bob", Type: "User"}, {ID: 3, Login: "carol", Type: "User"}} {
		if err := accounts.UpsertUser(ctx, &u, now); err != nil {
			t.Fatal(err)
		}
		err := accounts.SaveTokens(ctx, &store.TokenRow{
			UserID: u.ID, Login: u.Login, App: "home", Access: []byte("sealed"), Refresh: []byte("sealed"),
			AccessExpiresAt: now.Add(time.Hour), RefreshExpiresAt: now.Add(24 * time.Hour),
		})
		if err != nil {
			t.Fatal(err)
		}
		if err := accounts.CreateSession(ctx, []byte("session-of-"+u.Login), u.ID, now, now.Add(time.Hour), "test"); err != nil {
			t.Fatal(err)
		}
	}

	code, stdout, stderr := s.admin(adminRevoke, "Bob")
	if code != exitOK || !strings.Contains(stdout, "signed Bob out everywhere") {
		t.Fatalf("lore admin revoke Bob = %d, stdout %q, stderr %q; want 0", code, stdout, stderr)
	}
	if _, err := accounts.Tokens(ctx, 2); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("Tokens(bob) = %v, want ErrNotFound: the tokens are forgotten", err)
	}
	if _, err := accounts.Session(ctx, []byte("session-of-bob"), now); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("Session(bob) = %v, want ErrNotFound: the session is gone", err)
	}
	if _, err := accounts.Tokens(ctx, 3); err != nil {
		t.Errorf("Tokens(carol) = %v, want carol's left alone", err)
	}
	if _, err := accounts.Session(ctx, []byte("session-of-carol"), now); err != nil {
		t.Errorf("Session(carol) = %v, want carol still signed in", err)
	}

	code, _, stderr = s.admin(adminRevoke, "mallory")
	if code != exitInvalid || !strings.Contains(stderr, `lore has never seen "mallory"`) {
		t.Errorf("lore admin revoke mallory = %d, stderr %q; want 1 and that nobody was found", code, stderr)
	}
}
