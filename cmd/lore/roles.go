package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/signal"
	"syscall"

	"github.com/donaldgifford/lore/internal/api"
	"github.com/donaldgifford/lore/internal/auth"
	"github.com/donaldgifford/lore/internal/config"
	"github.com/donaldgifford/lore/internal/dispatch"
	"github.com/donaldgifford/lore/internal/github/act"
	"github.com/donaldgifford/lore/internal/ingest"
	"github.com/donaldgifford/lore/internal/observability"
	"github.com/donaldgifford/lore/internal/seal"
	"github.com/donaldgifford/lore/internal/search"
	"github.com/donaldgifford/lore/internal/service"
	"github.com/donaldgifford/lore/internal/store"
	"github.com/donaldgifford/lore/internal/temporal"
	"github.com/donaldgifford/lore/internal/worker"
)

// runAPI is `lore api`: the HTTP API the UI's BFF calls.
func runAPI(args []string, stdout, stderr io.Writer) int {
	return runRole(cmdAPI, args, stdout, stderr, func(ctx context.Context, r *role, mux *http.ServeMux) error {
		if err := r.openStore(ctx); err != nil {
			return err
		}
		metrics, err := observability.NewMetrics(r.meters)
		if err != nil {
			return err
		}
		signIn, err := r.signIn(ctx, metrics)
		if err != nil {
			return err
		}
		// Temporal is not required: an action is GitHub's the moment
		// GitHub takes it, and the webhook tells the worker if the hint
		// cannot.
		c, tcfg, err := r.dialTemporal(ctx, false)
		if err != nil {
			return err
		}
		reader := store.NewReader(r.store)
		health := store.NewHealth(r.store)
		searchOpts := &service.SearchOptions{Reader: reader, Index: health, Metrics: metrics}
		if r.cfg.Search.Enabled() {
			sc, err := r.searchClient(r.cfg.Search.SearchKeyFile)
			if err != nil {
				return err
			}
			searchOpts.Engine = sc
		}
		// The status page's report, computed on a timer: its handler
		// reads only the last one, so it answers while Postgres is down.
		statusOpts := &service.StatusOptions{
			Reader: health, Temporal: &temporalStatus{Client: c, TaskQueue: tcfg.TaskQueue},
			SearchEnabled: r.cfg.Search.Enabled(), RepairEvery: r.cfg.Sync.RepairEvery, Logger: r.log,
		}
		if tr, ok := signIn.sealer.(*seal.Transit); ok {
			statusOpts.Sealer = tr
		}
		status := service.NewStatus(statusOpts)
		r.background("status", status.Run)
		srv := api.NewServer(&api.Options{
			Build: api.Build{Version: version, Commit: commit, Date: date},
			Auth:  signIn.auth,
			Inbox: service.NewInbox(reader, nil),
			Threads: service.NewThreads(&service.ThreadsOptions{
				Reader: reader, WebBase: signIn.webBase, BodiesStored: r.cfg.Sync.CommentBodies,
			}),
			Review: service.NewReview(&service.ReviewOptions{
				Reader: reader, State: store.NewReviews(r.store), Tokens: signIn.tokens, WebBase: signIn.webBase,
				Actions: service.ActionOptions{
					Enabled: r.cfg.Actions.Enabled, Footer: r.cfg.Actions.ReviewFooter,
					Audit: store.NewAudit(r.store),
					Actor: func(ctx context.Context, p *auth.Person, fn func(context.Context, *act.Client) error) error {
						return act.As(ctx, signIn.tokens, p, fn)
					},
					Hinter:  &dispatch.Starter{Client: c, TaskQueue: tcfg.TaskQueue, Debounce: r.cfg.Sync.Debounce},
					Logger:  r.log,
					Metrics: metrics,
				},
			}),
			Search: service.NewSearch(searchOpts),
			Status: status,
			Logger: r.log,
		})
		mux.Handle(api.BasePath+"/", srv.Handler())
		return nil
	})
}

// runIngest is `lore ingest`: the webhook receiver, and the dispatcher
// that hands what the webhooks ask for to Temporal.
func runIngest(args []string, stdout, stderr io.Writer) int {
	return runRole(cmdIngest, args, stdout, stderr, func(ctx context.Context, r *role, mux *http.ServeMux) error {
		if err := r.openStore(ctx); err != nil {
			return err
		}
		secrets, err := ingest.ReadSecrets(r.cfg)
		if err != nil {
			return err
		}
		metrics, err := observability.NewMetrics(r.meters)
		if err != nil {
			return err
		}
		// Temporal is not required: a delivery is recorded and answered
		// whether or not the work it asks for can be handed on yet.
		c, tcfg, err := r.dialTemporal(ctx, false)
		if err != nil {
			return err
		}
		w := r.writer()
		if err := metrics.ObserveOutbox(w.OutboxDepthByKind); err != nil {
			return err
		}
		d := dispatch.NewDispatcher(w,
			&dispatch.Starter{Client: c, TaskQueue: tcfg.TaskQueue, Debounce: r.cfg.Sync.Debounce}, r.log, 0)
		r.background("dispatcher", d.Run)
		mux.Handle(ingest.Path, observability.ServerSpans(ingest.Path, ingest.NewHandler(&ingest.Options{
			Config: r.cfg, Secrets: secrets, Store: w, Metrics: metrics, Logger: r.log, Wake: d.Wake,
		})))
		return nil
	})
}

// runWorker is `lore worker`: the Temporal worker.
func runWorker(args []string, stdout, stderr io.Writer) int {
	return runRole(cmdWorker, args, stdout, stderr, func(ctx context.Context, r *role, _ *http.ServeMux) error {
		if err := r.openStore(ctx); err != nil {
			return err
		}
		c, tcfg, err := r.dialTemporal(ctx, true)
		if err != nil {
			return err
		}
		if err := temporal.CheckServerVersion(ctx, c, temporal.MinServerVersion); err != nil {
			return err
		}
		wc, err := temporal.WorkerConfigFromEnv(tcfg, version)
		if err != nil {
			return err
		}
		metrics, err := observability.NewMetrics(r.meters)
		if err != nil {
			return err
		}
		opts := &worker.Options{
			Config: r.cfg, Temporal: c, Worker: wc, Store: r.writer(), Metrics: metrics, Logger: r.log,
		}
		var sc *search.Client
		if r.cfg.Search.Enabled() {
			if sc, err = r.searchClient(r.cfg.Search.IndexKeyFile); err != nil {
				return err
			}
			opts.Search = sc
		}
		w := worker.New(opts)
		r.health.Add(observability.Check{Name: "worker", Check: func(context.Context) error {
			if !w.Started() {
				return errors.New("not started")
			}
			return nil
		}})
		r.background("worker", w.Run)
		if sc != nil {
			starter := &dispatch.Starter{Client: c, TaskQueue: wc.TaskQueue}
			st := opts.Store
			r.background("search index watch", func(ctx context.Context) error {
				return worker.WatchIndex(ctx, st, sc, starter, metrics, r.log)
			})
		}
		return nil
	})
}

// runMigrate is `lore migrate [--config file]`: apply the store schema as
// the migrator role, then exit. It is a no-op when the schema is current,
// so it is safe to run before every rollout.
func runMigrate(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet(cmdMigrate, flag.ContinueOnError)
	fs.SetOutput(stderr)
	path := fs.String("config", configPath(), "config file")
	if err := fs.Parse(args); err != nil || fs.NArg() != 0 {
		return exitUsage
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
	defer stop()
	if err := migrate(ctx, *path, stdout, stderr); err != nil {
		return write(stderr, exitInvalid, "lore migrate: %v\n", err)
	}
	return exitOK
}

func migrate(ctx context.Context, path string, stdout, stderr io.Writer) error {
	log, err := observability.NewLogger(stdout, os.Getenv(envLogLevel))
	if err != nil {
		return err
	}
	cfg, diags := config.Load(path)
	if _, err := diags.WriteTo(stderr); err != nil {
		return fmt.Errorf("write diagnostics: %w", err)
	}
	if diags.HasErrors() {
		return fmt.Errorf("%s: %w", path, errInvalidConfig)
	}

	dsn, err := cfg.Store.MigratorDSN()
	if err != nil {
		return err
	}
	res, err := store.Migrate(ctx, dsn.Reveal(), log)
	if err != nil {
		return err
	}
	log.InfoContext(ctx, "store schema is current", "version", res.Version, "applied", len(res.Applied))
	return nil
}
