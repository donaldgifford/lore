// Package observability holds lore's logs, metrics and health endpoints:
// a JSON slog logger, an OpenTelemetry meter provider exported to
// Prometheus, and the /healthz and /readyz handlers every role serves.
//
// # Field names
//
// Log lines and span attributes use one set of names, the Field
// constants, in every role and in the UI's BFF (ui/server/log.ts):
//
//	request_id       the X-Request-Id of an API request
//	delivery_id      a webhook delivery, and the first one a sync answers
//	deliveries       how many hints one sync answered
//	event, action    a webhook's event name and payload action
//	app              the app block in lore.hcl
//	installation_id  a GitHub App installation
//	repo_id, number  a repository's numeric id, and a thread in it
//	user_id          the signed-in person's numeric GitHub id
//	outcome          how a delivery, an action or a sync ended
//	method, route    an HTTP method and the route pattern, never the path
//	status, bytes    an HTTP status and the size of the response body
//	duration_ms      how long something took
//	trace_id         the trace a line was logged in
//	span_id          the span a line was logged in
//	error            an error's text
//
// None of them carries a name a person could read as theirs: logins,
// repository and owner names and query text are never logged or traced.
// A repository is its id, and a person is their GitHub id.
//
// # Metrics
//
// Metrics holds every instrument the roles export, named by the Metric
// constants. The api role records people's visibility lookups and
// refreshes, actions, secondary-limit pauses and token refreshes; ingest
// and worker record webhooks, syncs, GraphQL cost and the outbox depth.
// The packages that record them see only a small interface of their own
// (visibility.Metrics, tokens.Metrics, service.ActionMetrics), so none
// imports this one to count. No label names a repository, an owner, an
// account or a login: TestNoLabelNamesAPersonOrRepository holds every
// series to a list of labels.
//
// Copied from github.com/donaldgifford/boop/internal/observability (health,
// log, logsafe and provider), since the shared module boop ADR-0007 plans
// is not published. The metric set and the field names are lore's own.
package observability
