// Package observability holds lore's logs, metrics and health endpoints:
// a JSON slog logger, an OpenTelemetry meter provider exported to
// Prometheus, and the /healthz and /readyz handlers every role serves.
//
// Copied from github.com/donaldgifford/boop/internal/observability (health,
// log, logsafe and provider), since the shared module boop ADR-0007 plans
// is not published. The metric set itself is lore's own.
package observability
