// Command fakegithub serves the fake GitHub on its own, for a lore that
// runs somewhere a test cannot hold the fake in its hand: the k3d suite
// (test/k3d). It starts with that suite's fixture and serves the levers
// of test/k3d/fixture beside GitHub's own paths.
//
//	LISTEN_ADDR          where to listen (default :8080)
//	WEBHOOK_URL          where lore's ingest role takes webhooks
//	WEBHOOK_SECRET_FILE  the webhook secret lore was given
//
// It accepts any App key and its OAuth client is the fake's default
// (fakegithub.Server.OAuthClient).
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/donaldgifford/lore/test/fakegithub"
	"github.com/donaldgifford/lore/test/k3d/fixture"
)

func main() {
	log := slog.New(slog.NewJSONHandler(os.Stderr, nil))
	if err := run(log); err != nil {
		log.Error("fakegithub stopped", "error", err)
		os.Exit(1)
	}
}

func run(log *slog.Logger) error {
	addr := os.Getenv("LISTEN_ADDR")
	if addr == "" {
		addr = ":8080"
	}
	fake, err := fakegithub.NewFake()
	if err != nil {
		return err
	}
	fake.SetAppID(fixture.AppID)
	if url := os.Getenv("WEBHOOK_URL"); url != "" {
		fake.SetWebhookURL(url)
	}
	if path := os.Getenv("WEBHOOK_SECRET_FILE"); path != "" {
		secret, err := os.ReadFile(path) //nolint:gosec // G304: the operator's own path, in a test cluster
		if err != nil {
			return fmt.Errorf("read the webhook secret: %w", err)
		}
		fake.SetWebhookSecret(strings.TrimSpace(string(secret)))
	}
	fixture.Seed(fake)

	srv := &http.Server{
		Addr:              addr,
		Handler:           fixture.Admin(fake),
		ReadHeaderTimeout: 10 * time.Second,
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
	defer stop()
	failed := make(chan error, 1)
	go func() { failed <- srv.ListenAndServe() }()
	log.Info("fakegithub listening", "addr", addr)

	select {
	case err := <-failed:
		return err
	case <-ctx.Done():
	}
	shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdown); err != nil {
		return fmt.Errorf("shut down: %w", err)
	}
	if err := <-failed; !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}
