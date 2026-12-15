package observability

import (
	"context"
	"fmt"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
)

// MeterName is the name of the meter lore's own instruments belong to.
const MeterName = "lore"

// Instrument names.
const (
	MetricWebhooks       = "lore_webhooks_total"
	MetricWebhookApplied = "lore_webhook_applied_seconds"
	MetricSyncLag        = "lore_sync_lag_seconds"
	MetricGraphQLPoints  = "lore_graphql_points_total"
	MetricOutboxDepth    = "lore_outbox_depth"

	MetricIndexLag        = "lore_index_lag_seconds"
	MetricIndexDocuments  = "lore_index_documents_total"
	MetricIndexFailures   = "lore_index_failures_total"
	MetricIndexRebuilt    = "lore_index_rebuilt_timestamp_seconds"
	MetricIndexDiffs      = "lore_index_verify_differences"
	MetricIndexUnexpected = "lore_index_unexpected_total"

	MetricSearches     = "lore_search_seconds"
	MetricSearchEngine = "lore_search_engine_seconds"

	MetricVisibilityLookups   = "lore_visibility_lookups_total"
	MetricVisibilityRefreshes = "lore_visibility_refreshes_total"
	MetricVisibilityRefresh   = "lore_visibility_refresh_seconds"
	MetricActions             = "lore_actions_total"
	MetricSecondaryPauses     = "lore_secondary_rate_limit_pauses_total"
	MetricTokenRefreshes      = "lore_token_refreshes_total" //nolint:gosec // G101: a metric name, not a credential.
	MetricOpenBaoLogins       = "lore_openbao_logins_total"
)

// applyBuckets suit the time a delivery takes to commit: milliseconds,
// against the eight seconds ingest allows itself. lagBuckets suit the
// time from a hint to its sync, which starts at the debounce and, when
// the budget is short, runs to the hour of a rate limit window.
var (
	applyBuckets = []float64{0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10}
	lagBuckets   = []float64{1, 2, 5, 10, 20, 30, 60, 120, 300, 600, 1800, 3600}
	// refreshBuckets suit reading a person's repository listing: a few
	// GitHub requests, more for someone in many installations.
	refreshBuckets = []float64{0.1, 0.25, 0.5, 1, 2, 5, 10, 30, 60}
)

// Metrics is lore's own instruments: what ingest and the worker record
// about webhooks and syncs. The rate budget's gauges are published by
// the workflow that holds it, through the Temporal SDK's meter (see
// workflows.MetricBudgetRemaining).
type Metrics struct {
	meter    metric.Meter
	webhooks metric.Int64Counter
	applied  metric.Float64Histogram
	syncLag  metric.Float64Histogram
	graphql  metric.Int64Counter

	lookups   metric.Int64Counter
	refreshes metric.Int64Counter
	refreshed metric.Float64Histogram
	actions   metric.Int64Counter
	pauses    metric.Int64Counter
	tokens    metric.Int64Counter
	logins    metric.Int64Counter

	indexLag        metric.Float64Histogram
	indexDocs       metric.Int64Counter
	indexFailures   metric.Int64Counter
	indexRebuilt    metric.Float64Gauge
	indexDiffs      metric.Int64Gauge
	indexUnexpected metric.Int64Counter

	searches     metric.Float64Histogram
	searchEngine metric.Float64Histogram
}

// NewMetrics creates the instruments on mp.
func NewMetrics(mp metric.MeterProvider) (*Metrics, error) {
	m := &Metrics{meter: mp.Meter(MeterName)}
	var err error
	if m.webhooks, err = m.meter.Int64Counter(MetricWebhooks,
		metric.WithDescription("Webhook deliveries received, by app, event and outcome. "+
			"Outcome unverified is a signature that did not check."),
	); err != nil {
		return nil, fmt.Errorf("observability: %s: %w", MetricWebhooks, err)
	}
	if m.applied, err = m.meter.Float64Histogram(MetricWebhookApplied,
		metric.WithDescription("Time from a delivery arriving to its events being committed."),
		metric.WithUnit("s"), metric.WithExplicitBucketBoundaries(applyBuckets...),
	); err != nil {
		return nil, fmt.Errorf("observability: %s: %w", MetricWebhookApplied, err)
	}
	if m.syncLag, err = m.meter.Float64Histogram(MetricSyncLag,
		metric.WithDescription("Time from the oldest hint a sync answers to the sync being committed, by class."),
		metric.WithUnit("s"), metric.WithExplicitBucketBoundaries(lagBuckets...),
	); err != nil {
		return nil, fmt.Errorf("observability: %s: %w", MetricSyncLag, err)
	}
	if m.graphql, err = m.meter.Int64Counter(MetricGraphQLPoints,
		metric.WithDescription("GraphQL rate limit points spent, by operation."),
	); err != nil {
		return nil, fmt.Errorf("observability: %s: %w", MetricGraphQLPoints, err)
	}
	if err := m.people(); err != nil {
		return nil, err
	}
	if err := m.index(); err != nil {
		return nil, fmt.Errorf("observability: index metrics: %w", err)
	}
	if m.searches, err = m.meter.Float64Histogram(MetricSearches,
		metric.WithDescription("Seconds a search took in the api, by kind (threads, comments) and outcome. The query is never recorded."),
		metric.WithUnit("s"), metric.WithExplicitBucketBoundaries(applyBuckets...)); err != nil {
		return nil, fmt.Errorf("observability: %s: %w", MetricSearches, err)
	}
	if m.searchEngine, err = m.meter.Float64Histogram(MetricSearchEngine,
		metric.WithDescription("Meilisearch's own time for a search, by kind (threads, comments)."),
		metric.WithUnit("s"), metric.WithExplicitBucketBoundaries(applyBuckets...)); err != nil {
		return nil, fmt.Errorf("observability: %s: %w", MetricSearchEngine, err)
	}
	return m, nil
}

// people creates the instruments about people: their visibility, their
// actions and their tokens. No label names a person or a repository.
func (m *Metrics) index() error {
	var err error
	if m.indexLag, err = m.meter.Float64Histogram(MetricIndexLag,
		metric.WithDescription("Seconds from a change recorded in the store to it written to the search index."),
		metric.WithUnit("s"), metric.WithExplicitBucketBoundaries(lagBuckets...)); err != nil {
		return err
	}
	if m.indexDocs, err = m.meter.Int64Counter(MetricIndexDocuments,
		metric.WithDescription("Search documents written or deleted, by operation (batch, rebuild).")); err != nil {
		return err
	}
	if m.indexFailures, err = m.meter.Int64Counter(MetricIndexFailures,
		metric.WithDescription("Failed index writes, by operation (batch, rebuild, verify).")); err != nil {
		return err
	}
	if m.indexRebuilt, err = m.meter.Float64Gauge(MetricIndexRebuilt,
		metric.WithDescription("When the live pair of indexes went live, Unix seconds."), metric.WithUnit("s")); err != nil {
		return err
	}
	if m.indexDiffs, err = m.meter.Int64Gauge(MetricIndexDiffs,
		metric.WithDescription("What the last check of the index found, by result (missing, extra, different).")); err != nil {
		return err
	}
	if m.indexUnexpected, err = m.meter.Int64Counter(MetricIndexUnexpected,
		metric.WithDescription("Differences a check of the index found that were not already waiting to be written: each is a bug.")); err != nil {
		return err
	}
	return nil
}

// IndexWritten records a write to the search index: the documents it
// wrote or deleted, and how long each change it carried had waited.
func (m *Metrics) IndexWritten(operation string, documents int, lags []time.Duration) {
	ctx := context.Background()
	m.indexDocs.Add(ctx, int64(documents), metric.WithAttributes(attribute.String("operation", operation)))
	for _, lag := range lags {
		m.indexLag.Record(ctx, lag.Seconds())
	}
}

// IndexFailed records a failed write to or check of the index.
func (m *Metrics) IndexFailed(operation string) {
	m.indexFailures.Add(context.Background(), 1, metric.WithAttributes(attribute.String("operation", operation)))
}

// IndexRebuilt records a pair going live.
func (m *Metrics) IndexRebuilt(at time.Time) {
	m.indexRebuilt.Record(context.Background(), float64(at.Unix()))
}

// IndexVerified records what a check of the index found.
func (m *Metrics) IndexVerified(missing, extra, different, unexpected int) {
	ctx := context.Background()
	for result, n := range map[string]int{"missing": missing, "extra": extra, "different": different} {
		m.indexDiffs.Record(ctx, int64(n), metric.WithAttributes(attribute.String("result", result)))
	}
	m.indexUnexpected.Add(ctx, int64(unexpected))
}

func (m *Metrics) people() error {
	var err error
	if m.lookups, err = m.meter.Int64Counter(MetricVisibilityLookups,
		metric.WithDescription("Visibility lookups, by result: fresh (the stored listing was used), "+
			"background (used, and a refresh started) or blocking (the request waited for a refresh)."),
	); err != nil {
		return fmt.Errorf("observability: %s: %w", MetricVisibilityLookups, err)
	}
	if m.refreshes, err = m.meter.Int64Counter(MetricVisibilityRefreshes,
		metric.WithDescription("Visibility refreshes, by mode (blocking or background) and outcome (ok, failed or revoked)."),
	); err != nil {
		return fmt.Errorf("observability: %s: %w", MetricVisibilityRefreshes, err)
	}
	if m.refreshed, err = m.meter.Float64Histogram(MetricVisibilityRefresh,
		metric.WithDescription("Time to read a person's repository listing from GitHub, by mode."),
		metric.WithUnit("s"), metric.WithExplicitBucketBoundaries(refreshBuckets...),
	); err != nil {
		return fmt.Errorf("observability: %s: %w", MetricVisibilityRefresh, err)
	}
	if m.actions, err = m.meter.Int64Counter(MetricActions,
		metric.WithDescription("Actions taken through lore, by action and by the outcome audit_log records "+
			"(done, refused or failed)."),
	); err != nil {
		return fmt.Errorf("observability: %s: %w", MetricActions, err)
	}
	if m.pauses, err = m.meter.Int64Counter(MetricSecondaryPauses,
		metric.WithDescription("Times an action waited out GitHub's secondary rate limit."),
	); err != nil {
		return fmt.Errorf("observability: %s: %w", MetricSecondaryPauses, err)
	}
	if m.tokens, err = m.meter.Int64Counter(MetricTokenRefreshes,
		metric.WithDescription("Token refreshes, by result: refreshed, raced (another caller had already "+
			"refreshed), spent (the person was signed out) or failed."),
	); err != nil {
		return fmt.Errorf("observability: %s: %w", MetricTokenRefreshes, err)
	}
	if m.logins, err = m.meter.Int64Counter(MetricOpenBaoLogins,
		metric.WithDescription("Logins to OpenBao through its Kubernetes auth method, by outcome (ok or failed)."),
	); err != nil {
		return fmt.Errorf("observability: %s: %w", MetricOpenBaoLogins, err)
	}
	return nil
}

// OpenBaoLogin counts one login to OpenBao by its outcome.
func (m *Metrics) OpenBaoLogin(outcome string) {
	m.logins.Add(context.Background(), 1, metric.WithAttributes(attribute.String("outcome", outcome)))
}

// VisibilityLookup counts one lookup of a person's repositories.
func (m *Metrics) VisibilityLookup(result string) {
	m.lookups.Add(context.Background(), 1, metric.WithAttributes(attribute.String("result", result)))
}

// VisibilityRefresh records one read of a person's listing.
func (m *Metrics) VisibilityRefresh(mode, outcome string, d time.Duration) {
	m.refreshes.Add(context.Background(), 1, metric.WithAttributes(
		attribute.String("mode", mode), attribute.String("outcome", outcome)))
	m.refreshed.Record(context.Background(), d.Seconds(), metric.WithAttributes(attribute.String("mode", mode)))
}

// Action counts one action and how it ended.
func (m *Metrics) Action(action, outcome string) {
	m.actions.Add(context.Background(), 1, metric.WithAttributes(
		attribute.String("action", action), attribute.String("outcome", outcome)))
}

// Searched records one search: which list, how it ended, how long it
// took in all and how long Meilisearch took (zero when it was not
// asked).
func (m *Metrics) Searched(in, outcome string, took, engine time.Duration) {
	ctx := context.Background()
	m.searches.Record(ctx, took.Seconds(), metric.WithAttributes(attribute.String("kind", in), attribute.String("outcome", outcome)))
	if engine > 0 {
		m.searchEngine.Record(ctx, engine.Seconds(), metric.WithAttributes(attribute.String("kind", in)))
	}
}

// SecondaryPause counts one wait for GitHub's secondary rate limit.
func (m *Metrics) SecondaryPause() {
	m.pauses.Add(context.Background(), 1)
}

// TokenRefresh counts one token refresh by its result.
func (m *Metrics) TokenRefresh(result string) {
	m.tokens.Add(context.Background(), 1, metric.WithAttributes(attribute.String("result", result)))
}

// Webhook counts one delivery.
func (m *Metrics) Webhook(app, event, outcome string) {
	m.webhooks.Add(context.Background(), 1, metric.WithAttributes(
		attribute.String("app", app), attribute.String("event", event), attribute.String("outcome", outcome)))
}

// WebhookApplied records how long a delivery took from arrival to
// commit.
func (m *Metrics) WebhookApplied(d time.Duration) {
	m.applied.Record(context.Background(), d.Seconds())
}

// Synced records a sync that changed the store.
func (m *Metrics) Synced(class string, lag time.Duration) {
	m.syncLag.Record(context.Background(), lag.Seconds(), metric.WithAttributes(attribute.String("class", class)))
}

// GraphQL records the points one query cost.
func (m *Metrics) GraphQL(operation string, points int) {
	m.graphql.Add(context.Background(), int64(points), metric.WithAttributes(attribute.String("operation", operation)))
}

// ObserveOutbox publishes the outbox's depth by kind, read with depth
// each time the metrics are collected. A depth of a kind ingest hands on
// that keeps growing means Temporal is not taking it; the index kind
// grows with a backfill or a rebuild, and is IndexBatch's to drain.
func (m *Metrics) ObserveOutbox(depth func(context.Context) (map[string]int64, error)) error {
	_, err := m.meter.Int64ObservableGauge(MetricOutboxDepth,
		metric.WithDescription("Outbox items waiting, by kind."),
		metric.WithInt64Callback(func(ctx context.Context, o metric.Int64Observer) error {
			kinds, err := depth(ctx)
			if err != nil {
				return err
			}
			for kind, n := range kinds {
				o.Observe(n, metric.WithAttributes(attribute.String("kind", kind)))
			}
			return nil
		}),
	)
	if err != nil {
		return fmt.Errorf("observability: %s: %w", MetricOutboxDepth, err)
	}
	return nil
}
