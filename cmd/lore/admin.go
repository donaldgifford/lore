package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"go.temporal.io/sdk/client"

	"github.com/donaldgifford/lore/internal/config"
	"github.com/donaldgifford/lore/internal/dispatch"
	"github.com/donaldgifford/lore/internal/store"
	"github.com/donaldgifford/lore/internal/temporal"
	"github.com/donaldgifford/lore/internal/workflows"
)

// The verbs of `lore admin`: what an operator does by hand, once, from
// inside a pod of the release (docs/runbook). Each reads the same
// lore.hcl the roles do and connects as the database role of the pod it
// is meant to be run in.
const (
	// adminRebuild empties the projections and replays the event log
	// into them. Run it in a worker or ingest pod (the writer's DSN).
	adminRebuild = "rebuild"
	// adminResync reads a repository's whole history from GitHub again.
	// Run it in a worker pod (the writer's DSN, and Temporal).
	adminResync = "resync"
	// adminRevoke signs a person out everywhere and forgets their
	// tokens. Run it in an api pod (the api role's DSN).
	adminRevoke = "revoke"
	// adminReindex builds a new pair of search indexes from the store and
	// makes it live. Run it in a worker pod (Temporal).
	adminReindex = "reindex"
	// adminVerifyIndex compares the search index with the store, queues
	// what differs, and says what it found. Run it in a worker pod.
	adminVerifyIndex = "verify-index"
)

// adminFunc is one verb. It prints what it did to stdout.
type adminFunc func(ctx context.Context, cfg *config.Config, stdout io.Writer) error

// runAdmin is `lore admin <verb> [--config file] [argument]`.
func runAdmin(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		return write(stderr, exitUsage, "%s", usage)
	}
	verb := args[0]
	fs := flag.NewFlagSet(cmdAdmin+" "+verb, flag.ContinueOnError)
	fs.SetOutput(stderr)
	path := fs.String("config", configPath(), "config file")
	if err := fs.Parse(args[1:]); err != nil {
		return exitUsage
	}
	do := adminVerb(verb, fs.Args())
	if do == nil {
		return write(stderr, exitUsage, "%s", usage)
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
	defer stop()
	cfg, diags := config.Load(*path)
	if _, err := diags.WriteTo(stderr); err != nil {
		return exitInvalid
	}
	if diags.HasErrors() {
		return write(stderr, exitInvalid, "lore admin %s: %s: %v\n", verb, *path, errInvalidConfig)
	}
	if err := do(ctx, cfg, stdout); err != nil {
		return write(stderr, exitInvalid, "lore admin %s: %v\n", verb, err)
	}
	return exitOK
}

// adminVerb returns what verb does with its arguments, or nil when the
// command line is not one of the verbs'.
func adminVerb(verb string, args []string) adminFunc {
	switch {
	case verb == adminRebuild && len(args) == 0:
		return rebuild
	case verb == adminReindex && len(args) == 0:
		return reindex
	case verb == adminVerifyIndex && len(args) == 0:
		return verifyIndex
	case verb == adminResync && len(args) == 1:
		return func(ctx context.Context, cfg *config.Config, stdout io.Writer) error {
			return resync(ctx, cfg, stdout, args[0])
		}
	case verb == adminRevoke && len(args) == 1:
		return func(ctx context.Context, cfg *config.Config, stdout io.Writer) error {
			return revokeLogin(ctx, cfg, stdout, args[0])
		}
	}
	return nil
}

// openWriter connects as lore_writer and returns the store's writer as
// lore.hcl configures it, as the worker has it.
func openWriter(ctx context.Context, cfg *config.Config) (*store.Writer, func(), error) {
	dsn, err := cfg.Store.WriterDSN()
	if err != nil {
		return nil, nil, fmt.Errorf("%w (run this in a worker pod: it holds the writer's DSN)", err)
	}
	pool, err := store.Open(ctx, dsn.Reveal())
	if err != nil {
		return nil, nil, err
	}
	var opts []store.WriterOption
	if !cfg.Sync.CommentBodies {
		opts = append(opts, store.WithMetadataOnly())
	}
	if cfg.Search.Enabled() {
		opts = append(opts, store.WithIndex())
	}
	return store.NewWriter(pool, opts...), pool.Close, nil
}

// dialTemporal connects as the worker does, for a verb that starts a
// workflow.
func dialTemporal(ctx context.Context) (client.Client, *temporal.Config, error) {
	tcfg, err := temporal.ConfigFromEnv()
	if err != nil {
		return nil, nil, fmt.Errorf("%w (run this in a worker pod: it has the Temporal environment)", err)
	}
	c, err := temporal.Dial(ctx, &tcfg, temporal.DialOptions{Logger: slog.New(slog.DiscardHandler)})
	if err != nil {
		return nil, nil, err
	}
	return c, &tcfg, nil
}

// errNoSearch is a search verb run with no search block.
var errNoSearch = errors.New("lore.hcl has no search block")

// reindex is `lore admin reindex`: it starts the one ReindexAll, or
// leaves the one running to finish.
func reindex(ctx context.Context, cfg *config.Config, stdout io.Writer) error {
	if !cfg.Search.Enabled() {
		return errNoSearch
	}
	c, tcfg, err := dialTemporal(ctx)
	if err != nil {
		return err
	}
	defer c.Close()
	starter := &dispatch.Starter{Client: c, TaskQueue: tcfg.TaskQueue}
	if err := starter.Reindex(ctx); err != nil {
		return err
	}
	_, err = fmt.Fprintf(stdout, "started the search index rebuild (workflow %s); search answers from the old index until it is done\n",
		workflows.ReindexAllID)
	return err
}

// verifyIndex is `lore admin verify-index`: the nightly check, now, and
// what it found.
func verifyIndex(ctx context.Context, cfg *config.Config, stdout io.Writer) error {
	if !cfg.Search.Enabled() {
		return errNoSearch
	}
	c, tcfg, err := dialTemporal(ctx)
	if err != nil {
		return err
	}
	defer c.Close()
	starter := &dispatch.Starter{Client: c, TaskQueue: tcfg.TaskQueue}
	res, err := starter.VerifyIndex(ctx)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(stdout, "missing %d, extra %d, different %d; %d with no work queued (each is a bug); the threads are queued\n",
		res.Missing, res.Extra, res.Different, res.Unexpected)
	return err
}

// rebuild is `lore admin rebuild`. The rebuild is one transaction:
// appends wait for it, and readers see the old projections until it
// commits.
func rebuild(ctx context.Context, cfg *config.Config, stdout io.Writer) error {
	w, done, err := openWriter(ctx, cfg)
	if err != nil {
		return err
	}
	defer done()
	res, err := w.Rebuild(ctx)
	if err != nil {
		return err
	}
	if _, err := fmt.Fprintf(stdout, "rebuilt the projections from %d events\n", res.Events); err != nil {
		return err
	}
	// The index was built from the projections that were just replaced.
	if !cfg.Search.Enabled() {
		return nil
	}
	if err := reindex(ctx, cfg, stdout); err != nil {
		return fmt.Errorf("the projections are rebuilt, but the search index rebuild did not start (run lore admin reindex): %w", err)
	}
	return nil
}

// errNoSuchRepo is a repository lore is not ingesting.
var errNoSuchRepo = errors.New("no such repository in scope")

// resetBackfill finds owner/name among the repositories in scope and
// marks its backfill as not begun, so the next one reads everything
// again. It returns the repository's id and its installation's.
func resetBackfill(ctx context.Context, w *store.Writer, name string) (repoID, installationID int64, err error) {
	owner, repo, ok := strings.Cut(name, "/")
	if !ok || owner == "" || repo == "" || strings.Contains(repo, "/") {
		return 0, 0, fmt.Errorf("%q is not an owner/repo name", name)
	}
	installations, err := w.Installations(ctx)
	if err != nil {
		return 0, 0, err
	}
	for i := range installations {
		repos, err := w.InstallationRepos(ctx, installations[i].ID)
		if err != nil {
			return 0, 0, err
		}
		for j := range repos {
			r := &repos[j]
			if !r.InScope || !strings.EqualFold(r.OwnerLogin, owner) || !strings.EqualFold(r.Name, repo) {
				continue
			}
			if err := w.SaveRepoSync(ctx, r.ID, store.RepoSync{State: store.BackfillPending}); err != nil {
				return 0, 0, err
			}
			return r.ID, r.InstallationID, nil
		}
	}
	return 0, 0, fmt.Errorf("%s: %w", name, errNoSuchRepo)
}

// resync is `lore admin resync owner/repo`. Temporal is dialled before
// anything is changed. If the start still fails after the backfill was
// marked as not begun, nothing is lost: the next repair starts every
// backfill that has not finished.
func resync(ctx context.Context, cfg *config.Config, stdout io.Writer, name string) error {
	tcfg, err := temporal.ConfigFromEnv()
	if err != nil {
		return fmt.Errorf("%w (run this in a worker pod: it has the Temporal environment)", err)
	}
	c, err := temporal.Dial(ctx, &tcfg, temporal.DialOptions{Logger: slog.New(slog.DiscardHandler)})
	if err != nil {
		return err
	}
	defer c.Close()
	w, done, err := openWriter(ctx, cfg)
	if err != nil {
		return err
	}
	defer done()

	repoID, installationID, err := resetBackfill(ctx, w, name)
	if err != nil {
		return err
	}
	starter := &dispatch.Starter{Client: c, TaskQueue: tcfg.TaskQueue, Debounce: cfg.Sync.Debounce}
	if err := starter.Backfill(ctx, installationID, repoID); err != nil {
		return fmt.Errorf("%s is marked for a backfill, which the next repair will start: %w", name, err)
	}
	_, err = fmt.Fprintf(stdout, "started the backfill of %s (repository %d, installation %d)\n", name, repoID, installationID)
	return err
}

// revokeLogin is `lore admin revoke login`. It does not keep the person
// out: that is the sign-in list's work (lore.hcl, signin).
func revokeLogin(ctx context.Context, cfg *config.Config, stdout io.Writer, login string) error {
	dsn, err := cfg.Store.APIDSN()
	if err != nil {
		return fmt.Errorf("%w (run this in an api pod: it holds the api role's DSN)", err)
	}
	pool, err := store.OpenAPI(ctx, dsn.Reveal())
	if err != nil {
		return err
	}
	defer pool.Close()
	n, err := store.NewAccounts(pool).RevokeLogin(ctx, login)
	if err != nil {
		return err
	}
	if n == 0 {
		return fmt.Errorf("lore has never seen %q", login)
	}
	_, err = fmt.Fprintf(stdout, "signed %s out everywhere and forgot their tokens\n", login)
	return err
}
