package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"slices"
	"sync"
	"syscall"

	"github.com/jackc/pgx/v5/pgxpool"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.temporal.io/sdk/client"

	"github.com/donaldgifford/lore/internal/config"
	"github.com/donaldgifford/lore/internal/observability"
	"github.com/donaldgifford/lore/internal/search"
	"github.com/donaldgifford/lore/internal/store"
	"github.com/donaldgifford/lore/internal/temporal"
)

// The environment contract the chart manages.
const (
	envConfig      = "LORE_CONFIG"
	envListenAddr  = "LISTEN_ADDR"
	envMetricsAddr = "METRICS_ADDR"
	envLogLevel    = "LOG_LEVEL"
	envPodName     = "POD_NAME"

	defaultConfigPath  = "/etc/lore/lore.hcl"
	defaultListenAddr  = ":8080"
	defaultMetricsAddr = ":9090"
)

// errInvalidConfig is returned when the config file has errors. The
// diagnostics have been written to stderr already.
var errInvalidConfig = errors.New("invalid config")

// configPath is the config file a command uses when --config is not given.
func configPath() string {
	if p := os.Getenv(envConfig); p != "" {
		return p
	}
	return defaultConfigPath
}

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

// role is what every long-running role has: its config, logger, meter
// provider and health checks. A role adds readiness checks and its own
// HTTP routes, then calls serve.
type role struct {
	name   string
	cfg    *config.Config
	log    *slog.Logger
	meters *sdkmetric.MeterProvider
	health *observability.Health
	// store is the role's connection pool, once openStore has run.
	store *pgxpool.Pool

	metricsHandler http.Handler
	// tasks run beside the role's HTTP server until the role stops.
	tasks []task
	// stops run in reverse order once the role has stopped serving.
	stops []func()
}

// task is long-running work a role does beside serving HTTP.
type task struct {
	name string
	run  func(context.Context) error
}

// background registers work to run until the role stops. It starts once
// the role's setup has succeeded; if it fails, the role stops.
func (r *role) background(name string, run func(context.Context) error) {
	r.tasks = append(r.tasks, task{name: name, run: run})
}

// onStop registers f to run once the role has stopped serving.
func (r *role) onStop(f func()) { r.stops = append(r.stops, f) }

// searchClient is a client for the configured Meilisearch, with the key
// in keyFile (the role's own: search_key_file or index_key_file). The
// caller checks cfg.Search.Enabled first. An empty keyFile is a
// Meilisearch with no master key, for local development.
func (r *role) searchClient(keyFile string) (*search.Client, error) {
	var key string
	if keyFile != "" {
		s, err := config.ReadSecret(keyFile, "search key")
		if err != nil {
			return nil, err
		}
		key = s.Reveal()
	}
	hc := &http.Client{Transport: observability.ClientTransport(nil, "meilisearch", nil, true)}
	return search.New(r.cfg.Search.URL, key, hc), nil
}

// dialTemporal connects to the cluster named by the TEMPORAL_* variables.
// A role that cannot work without Temporal requires it: the connection
// is made now and is a readiness check. A role that only hands work to
// Temporal does not: its client connects on first use, and Temporal
// being down does not make the role unready.
func (r *role) dialTemporal(ctx context.Context, required bool) (client.Client, *temporal.Config, error) {
	cfg, err := temporal.ConfigFromEnv()
	if err != nil {
		return nil, nil, err
	}
	c, err := temporal.Dial(ctx, &cfg, temporal.DialOptions{Logger: r.log, MeterProvider: r.meters, Lazy: !required})
	if err != nil {
		return nil, nil, err
	}
	r.onStop(c.Close)
	if required {
		r.health.Add(observability.Check{Name: "temporal", Check: func(ctx context.Context) error {
			return temporal.Ping(ctx, c)
		}})
	}
	return c, &cfg, nil
}

// writer returns the store's writer as lore.hcl configures it. openStore
// must have run.
func (r *role) writer() *store.Writer {
	var opts []store.WriterOption
	if !r.cfg.Sync.CommentBodies {
		opts = append(opts, store.WithMetadataOnly())
	}
	if r.cfg.Search.Enabled() {
		opts = append(opts, store.WithIndex())
	}
	return store.NewWriter(r.store, opts...)
}

// openStore connects the role to the store, as r.store, and makes the
// connection a readiness check. The api role connects as lore_api, with a statement
// timeout; ingest and the worker connect as lore_writer. A store whose
// schema is older than this build needs is an error: run lore migrate.
func (r *role) openStore(ctx context.Context) error {
	dsn, open := r.cfg.Store.WriterDSN, store.Open
	if r.name == cmdAPI {
		dsn, open = r.cfg.Store.APIDSN, store.OpenAPI
	}
	secret, err := dsn()
	if err != nil {
		return err
	}
	pool, err := open(ctx, secret.Reveal())
	if err != nil {
		return err
	}
	r.store = pool
	r.onStop(pool.Close)
	r.health.Add(observability.Check{Name: "store", Check: pool.Ping})
	return nil
}

// roleFunc runs a role's own work until ctx ends. mux is served on
// LISTEN_ADDR beside the health endpoints.
type roleFunc func(ctx context.Context, r *role, mux *http.ServeMux) error

// runRole is the shared body of `lore <role> [--config file]`: parse the
// flags, run until SIGTERM or SIGINT, and turn the result into an exit
// code.
func runRole(name string, args []string, stdout, stderr io.Writer, fn roleFunc) int {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(stderr)
	path := fs.String("config", configPath(), "config file")
	if err := fs.Parse(args); err != nil || fs.NArg() != 0 {
		return exitUsage
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
	defer stop()
	if err := startRole(ctx, name, *path, stdout, stderr, fn); err != nil {
		return write(stderr, exitInvalid, "lore %s: %v\n", name, err)
	}
	return exitOK
}

// startRole builds the role and serves it until ctx ends.
func startRole(ctx context.Context, name, path string, stdout, stderr io.Writer, fn roleFunc) error {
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
	mp, metricsHandler, err := observability.NewMeterProvider(temporal.MetricViews()...)
	if err != nil {
		return err
	}
	tracing, err := observability.NewTracing(ctx, &observability.TracingOptions{
		Service: "lore-" + name, Version: version, Logger: log, Meters: mp,
	})
	if err != nil {
		return err
	}
	r := &role{
		name:           name,
		cfg:            cfg,
		log:            log.With("role", name, "pod", os.Getenv(envPodName)),
		meters:         mp,
		health:         observability.NewHealth(),
		metricsHandler: metricsHandler,
	}
	defer func() {
		if err := mp.Shutdown(context.WithoutCancel(ctx)); err != nil {
			r.log.Warn("meter provider shutdown", observability.FieldError, err)
		}
		if err := tracing.Shutdown(context.WithoutCancel(ctx)); err != nil {
			r.log.Warn("tracer provider shutdown", observability.FieldError, err)
		}
	}()
	return r.serve(ctx, fn)
}

// serve runs the role's work, the listen server and the metrics server
// until ctx ends or one of them fails, then waits for all three.
func (r *role) serve(ctx context.Context, fn roleFunc) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	mux := http.NewServeMux()
	mux.Handle("/healthz", r.health.Handler())
	mux.Handle("/readyz", r.health.Handler())
	metrics := http.NewServeMux()
	metrics.Handle("GET /metrics", r.metricsHandler)

	listen := envOr(envListenAddr, defaultListenAddr)
	metricsAddr := envOr(envMetricsAddr, defaultMetricsAddr)
	r.log.Info("starting", "version", version, "listen", listen, "metrics", metricsAddr)

	var (
		wg   sync.WaitGroup
		mu   sync.Mutex
		errs []error
	)
	run := func(what string, f func() error) {
		wg.Go(func() {
			defer cancel()
			if err := f(); err != nil && !errors.Is(err, context.Canceled) {
				mu.Lock()
				errs = append(errs, fmt.Errorf("%s: %w", what, err))
				mu.Unlock()
			}
		})
	}
	run("metrics", func() error { return observability.Serve(ctx, metricsAddr, metrics) })
	run(r.name, func() error {
		if err := fn(ctx, r, mux); err != nil {
			return err
		}
		for _, t := range r.tasks {
			run(t.name, func() error { return t.run(ctx) })
		}
		return observability.Serve(ctx, listen, mux)
	})
	wg.Wait()
	for _, stop := range slices.Backward(r.stops) {
		stop()
	}
	r.log.Info("stopped")
	return errors.Join(errs...)
}
