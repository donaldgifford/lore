//go:build integration

package store_test

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/donaldgifford/lore/internal/store"
	"github.com/donaldgifford/lore/internal/store/storetest"
)

// server is the Postgres container every test in this package shares.
// Each test takes its own database on it.
var server *storetest.Server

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

	server = srv
	return m.Run()
}

// env is one migrated database and the three ways into it.
type env struct {
	db     *storetest.Database
	writer *store.Writer
	// pool is the writer's, for a Writer with other options.
	pool   *pgxpool.Pool
	reader *store.Reader
	// api is the pool the api role reads and writes through.
	api *pgxpool.Pool
	// super sees every table, for assertions.
	super *pgxpool.Pool
}

func newEnv(t *testing.T) *env {
	t.Helper()

	ctx := t.Context()
	database := server.Database(t)
	if _, err := store.Migrate(ctx, database.OwnerDSN(), discard()); err != nil {
		t.Fatalf("Migrate() = %v", err)
	}

	writer, err := store.Open(ctx, database.WriterDSN())
	if err != nil {
		t.Fatalf("Open(writer) = %v", err)
	}
	t.Cleanup(writer.Close)

	api, err := store.OpenAPI(ctx, database.APIDSN())
	if err != nil {
		t.Fatalf("OpenAPI() = %v", err)
	}
	t.Cleanup(api.Close)

	super, err := pgxpool.New(ctx, database.SuperDSN())
	if err != nil {
		t.Fatalf("connect as superuser: %v", err)
	}
	t.Cleanup(super.Close)

	return &env{
		db:     database,
		writer: store.NewWriter(writer),
		pool:   writer,
		reader: store.NewReader(api),
		api:    api,
		super:  super,
	}
}

func discard() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

// projections are the tables a rebuild must reproduce.
var projections = []string{
	"installations", "owners", "repos", "users", "teams", "team_members",
	"threads", "pulls", "pull_files", "entries", "timeline", "labels",
	"thread_labels", "review_requests", "assignees",
}

// dump returns every projection table as sorted JSON, so two databases
// can be compared.
func (e *env) dump(t *testing.T) map[string]string {
	t.Helper()

	out := make(map[string]string, len(projections))
	for _, table := range projections {
		var rows string
		err := e.super.QueryRow(t.Context(), fmt.Sprintf(
			`SELECT coalesce(jsonb_agg(to_jsonb(t) ORDER BY to_jsonb(t)::text), '[]')::text FROM %s t`, table,
		)).Scan(&rows)
		if err != nil {
			t.Fatalf("dump %s: %v", table, err)
		}
		out[table] = rows
	}
	return out
}

// diff reports the tables that differ between two dumps.
func diff(t *testing.T, what string, got, want map[string]string) {
	t.Helper()

	for _, table := range projections {
		if got[table] != want[table] {
			t.Errorf("%s: table %s differs\n got: %s\nwant: %s", what, table, got[table], want[table])
		}
	}
}

func (e *env) count(t *testing.T, query string, args ...any) int {
	t.Helper()

	var n int
	if err := e.super.QueryRow(t.Context(), query, args...).Scan(&n); err != nil {
		t.Fatalf("count %q: %v", query, err)
	}
	return n
}

func (e *env) appendAll(t *testing.T, events ...store.Event) []store.Outcome {
	t.Helper()

	// One at a time, the way they arrive, so each is its own transaction.
	out := make([]store.Outcome, 0, len(events))
	for i := range events {
		got, err := e.writer.AppendAndApply(t.Context(), events[i])
		if err != nil {
			t.Fatalf("AppendAndApply(%s) = %v", events[i].Key, err)
		}
		out = append(out, got...)
	}
	return out
}

// The fixture: one installation on an organisation, a public and a
// private repository, and a few people.
const (
	installationID = 9001
	publicRepoID   = 101
	privateRepoID  = 102
)

var (
	t0 = time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)

	org   = store.User{ID: 1, Login: "acme", Type: "Organization"}
	alice = store.User{ID: 11, Login: "alice", Name: "Alice", Type: "User"}
	bob   = store.User{ID: 12, Login: "bob", Type: "User"}
	bot   = store.User{ID: 13, Login: "renovate[bot]", Type: "Bot"}
)

// at is a time minutes after t0.
func at(minutes int) time.Time { return t0.Add(time.Duration(minutes) * time.Minute) }

func atp(minutes int) *time.Time {
	v := at(minutes)
	return &v
}

func event(key string, observed int, m store.Mutation) store.Event {
	return store.Event{
		Key:            key,
		Source:         store.SourceSync,
		InstallationID: installationID,
		ActorLogin:     alice.Login,
		ObservedAt:     at(observed),
		Mutation:       m,
	}
}

func repo(id int64, name string, private, inScope bool) store.Repo {
	return store.Repo{
		ID: id, Owner: org, Name: name, InstallationID: installationID,
		Private: private, DefaultBranch: "main", InScope: inScope,
	}
}

// setup is the events every scenario starts from.
func setup() []store.Event {
	return []store.Event{
		event("setup:installation", 0, &store.InstallationUpserted{Installation: store.Installation{
			ID: installationID, App: "lore", Account: org, RepositorySelection: "all",
		}}),
		event("setup:repo:public", 0, &store.RepoUpserted{Repo: repo(publicRepoID, "widgets", false, true)}),
		event("setup:repo:private", 0, &store.RepoUpserted{Repo: repo(privateRepoID, "secrets", true, true)}),
	}
}

// thread is pull request number in repoID as it was at updated minutes.
func thread(repoID int64, number, updated int, head string) store.Thread {
	return store.Thread{
		RepoID: repoID, Number: number, NodeID: fmt.Sprintf("PR_%d_%d", repoID, number),
		Title: fmt.Sprintf("Change %d (as of %d)", number, updated), Body: "why",
		State: store.StateOpen, Author: &alice,
		BaseRef: "main", BaseSHA: "base0", HeadRef: "feature", HeadSHA: head,
		CreatedAt: at(1), UpdatedAt: at(updated), HeadChangedAt: atp(updated),
	}
}

func synced(repoID int64, number, updated int, head, checks string) *store.ThreadSynced {
	return &store.ThreadSynced{
		Thread:         thread(repoID, number, updated, head),
		CommentsCount:  2,
		Additions:      10,
		Deletions:      3,
		ChangedFiles:   2,
		Mergeable:      "MERGEABLE",
		ReviewDecision: "REVIEW_REQUIRED",
		ChecksState:    checks,
		Labels:         []store.Label{{Name: "bug", Color: "d73a4a"}, {Name: "area/api", Color: "0e8a16"}},
		ReviewRequests: []store.ReviewRequest{
			{Kind: store.ReviewerUser, ID: bob.ID, Name: bob.Login},
			{Kind: store.ReviewerTeam, ID: 501, Name: "platform"},
		},
		Assignees: []store.User{alice},
		Files: []store.File{
			{Path: "b.go", Status: "modified", Additions: 4, Deletions: 3},
			{Path: "a.go", Status: "added", Additions: 6},
		},
	}
}

func review(id int64, repoID int64, number int, state string, updated int) *store.EntryUpserted {
	return &store.EntryUpserted{Entry: store.Entry{
		Kind: store.EntryReview, ID: id, RepoID: repoID, Number: number,
		Author: &bob, Body: "looks right", State: state, CommitSHA: "head1",
		CreatedAt: at(updated), UpdatedAt: at(updated),
	}}
}

func comment(id int64, repoID int64, number int, body string, updated int) *store.EntryUpserted {
	return &store.EntryUpserted{Entry: store.Entry{
		Kind: store.EntryComment, ID: id, RepoID: repoID, Number: number,
		Author: &bot, Body: body, CreatedAt: at(5), UpdatedAt: at(updated),
	}}
}
