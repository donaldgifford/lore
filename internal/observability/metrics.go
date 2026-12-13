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
)

// applyBuckets suit the time a delivery takes to commit: milliseconds,
// against the eight seconds ingest allows itself. lagBuckets suit the
// time from a hint to its sync, which starts at the debounce and, when
// the budget is short, runs to the hour of a rate limit window.
var (
	applyBuckets = []float64{0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10}
	lagBuckets   = []float64{1, 2, 5, 10, 20, 30, 60, 120, 300, 600, 1800, 3600}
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
	return m, nil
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

// ObserveOutbox publishes the outbox's depth, read with depth each time
// the metrics are collected. A depth that keeps growing means Temporal
// is not taking what ingest hands it.
func (m *Metrics) ObserveOutbox(depth func(context.Context) (int64, error)) error {
	_, err := m.meter.Int64ObservableGauge(MetricOutboxDepth,
		metric.WithDescription("Outbox items waiting to be handed to Temporal."),
		metric.WithInt64Callback(func(ctx context.Context, o metric.Int64Observer) error {
			n, err := depth(ctx)
			if err != nil {
				return err
			}
			o.Observe(n)
			return nil
		}),
	)
	if err != nil {
		return fmt.Errorf("observability: %s: %w", MetricOutboxDepth, err)
	}
	return nil
}
