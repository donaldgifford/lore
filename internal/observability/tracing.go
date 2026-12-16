package observability

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"sync/atomic"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	"go.opentelemetry.io/otel/metric"
	metricnoop "go.opentelemetry.io/otel/metric/noop"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	semconv "go.opentelemetry.io/otel/semconv/v1.43.0"
	"go.opentelemetry.io/otel/trace"
	"go.opentelemetry.io/otel/trace/noop"
)

// The standard variables that name where traces go. With neither set, or
// OTEL_TRACES_EXPORTER=none, nothing is exported.
const (
	envOTLPEndpoint       = "OTEL_EXPORTER_OTLP_ENDPOINT"
	envOTLPTracesEndpoint = "OTEL_EXPORTER_OTLP_TRACES_ENDPOINT"
	envTracesExporter     = "OTEL_TRACES_EXPORTER"
)

// Tracing is the process's tracer provider and how to stop it.
type Tracing struct {
	// Provider is also installed as the global provider.
	Provider trace.TracerProvider
	// Enabled reports whether spans are exported anywhere.
	Enabled bool

	shutdown func(context.Context) error
}

// Shutdown flushes and stops the exporter. It is a no-op when tracing is
// off.
func (t *Tracing) Shutdown(ctx context.Context) error {
	if t.shutdown == nil {
		return nil
	}
	return t.shutdown(ctx)
}

// TracingOptions configure NewTracing.
type TracingOptions struct {
	// Service is service.name: "lore-api", "lore-ingest", "lore-worker".
	Service string
	// Version is service.version.
	Version string
	// Logger gets the first failed export, so a wrong endpoint does not
	// look like success. slog.Default when nil.
	Logger *slog.Logger
	// Meters counts failed exports as MetricTraceExportFailures. No count
	// is kept when nil.
	Meters metric.MeterProvider
}

// NewTracing installs the W3C trace-context propagator, always, so a
// traceparent passes through a role that exports nothing. It then
// exports spans over OTLP/HTTP when an endpoint is set in the standard
// OTEL_* variables, which configure everything else too: headers,
// timeout, and OTEL_TRACES_SAMPLER and its argument. With no endpoint
// the provider is a no-op, and the role behaves and logs as before.
func NewTracing(ctx context.Context, opts *TracingOptions) (*Tracing, error) {
	otel.SetTextMapPropagator(propagation.NewCompositeTextMapPropagator(
		propagation.TraceContext{}, propagation.Baggage{}))
	if !tracingConfigured() {
		tp := noop.NewTracerProvider()
		otel.SetTracerProvider(tp)
		return &Tracing{Provider: tp}, nil
	}

	var exp sdktrace.SpanExporter
	exp, err := otlptracehttp.New(ctx)
	if err != nil {
		return nil, fmt.Errorf("observability: OTLP trace exporter: %w", err)
	}
	exp, err = watchExports(exp, opts.Logger, opts.Meters)
	if err != nil {
		return nil, err
	}
	// OTEL_SERVICE_NAME and OTEL_RESOURCE_ATTRIBUTES, read by WithFromEnv,
	// override the defaults given here.
	res, err := resource.New(ctx,
		resource.WithAttributes(semconv.ServiceName(opts.Service), semconv.ServiceVersion(opts.Version)),
		resource.WithFromEnv(), resource.WithTelemetrySDK())
	if err != nil {
		return nil, fmt.Errorf("observability: trace resource: %w", err)
	}
	// The SDK reads OTEL_TRACES_SAMPLER and OTEL_TRACES_SAMPLER_ARG
	// itself when no sampler is given here.
	tp := sdktrace.NewTracerProvider(sdktrace.WithBatcher(exp), sdktrace.WithResource(res))
	otel.SetTracerProvider(tp)
	return &Tracing{Provider: tp, Enabled: true, shutdown: tp.Shutdown}, nil
}

func tracingConfigured() bool {
	if strings.EqualFold(strings.TrimSpace(os.Getenv(envTracesExporter)), "none") {
		return false
	}
	return os.Getenv(envOTLPEndpoint) != "" || os.Getenv(envOTLPTracesEndpoint) != ""
}

// MetricTraceExportFailures counts span batches the exporter could not
// send.
const MetricTraceExportFailures = "lore_trace_export_failures_total"

// watchedExporter logs the first failed export and counts every one.
// The SDK's own error handler only reaches the global otel logger, which
// lore does not configure, so without this a wrong endpoint is silent.
type watchedExporter struct {
	sdktrace.SpanExporter

	log      *slog.Logger
	failures metric.Int64Counter
	logged   atomic.Bool
}

func watchExports(exp sdktrace.SpanExporter, log *slog.Logger, mp metric.MeterProvider) (sdktrace.SpanExporter, error) {
	if log == nil {
		log = slog.Default()
	}
	if mp == nil {
		mp = metricnoop.NewMeterProvider()
	}
	failures, err := mp.Meter(MeterName).Int64Counter(MetricTraceExportFailures,
		metric.WithDescription("Span batches the OTLP exporter could not send."))
	if err != nil {
		return nil, fmt.Errorf("observability: %s: %w", MetricTraceExportFailures, err)
	}
	return &watchedExporter{SpanExporter: exp, log: log, failures: failures}, nil
}

func (w *watchedExporter) ExportSpans(ctx context.Context, spans []sdktrace.ReadOnlySpan) error {
	err := w.SpanExporter.ExportSpans(ctx, spans)
	if err == nil {
		return nil
	}
	w.failures.Add(context.WithoutCancel(ctx), 1)
	if w.logged.CompareAndSwap(false, true) {
		w.log.WarnContext(ctx, "trace export failed; later failures are only counted in "+MetricTraceExportFailures,
			"spans", len(spans), FieldError, err)
	}
	return err
}
