package observability

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"slices"
	"testing"

	"go.opentelemetry.io/otel"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
)

func TestNewTracing(t *testing.T) {
	tests := []struct {
		name        string
		env         map[string]string
		wantEnabled bool
	}{
		{name: "no endpoint", wantEnabled: false},
		{name: "an endpoint", env: map[string]string{envOTLPEndpoint: "http://127.0.0.1:4318"}, wantEnabled: true},
		{name: "a traces endpoint", env: map[string]string{envOTLPTracesEndpoint: "http://127.0.0.1:4318/v1/traces"}, wantEnabled: true},
		{
			name:        "exporter none",
			env:         map[string]string{envOTLPEndpoint: "http://127.0.0.1:4318", envTracesExporter: "none"},
			wantEnabled: false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv(envOTLPEndpoint, "")
			t.Setenv(envOTLPTracesEndpoint, "")
			t.Setenv(envTracesExporter, "")
			for k, v := range tt.env {
				t.Setenv(k, v)
			}
			tr, err := NewTracing(t.Context(), &TracingOptions{Service: "lore-test", Version: "v0"})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = tr.Shutdown(t.Context()) })
			if tr.Enabled != tt.wantEnabled {
				t.Errorf("Enabled = %t, want %t", tr.Enabled, tt.wantEnabled)
			}
			if fields := otel.GetTextMapPropagator().Fields(); !slices.Contains(fields, "traceparent") {
				t.Errorf("propagator fields = %v, want traceparent", fields)
			}
		})
	}
}

type failingExporter struct{ calls int }

func (f *failingExporter) ExportSpans(context.Context, []sdktrace.ReadOnlySpan) error {
	f.calls++
	return errors.New("connection refused")
}
func (*failingExporter) Shutdown(context.Context) error { return nil }

func TestFailedExportsAreLoggedOnceAndCounted(t *testing.T) {
	var buf bytes.Buffer
	reader := sdkmetric.NewManualReader()
	mp := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))
	exp, err := watchExports(new(failingExporter), slog.New(slog.NewJSONHandler(&buf, nil)), mp)
	if err != nil {
		t.Fatal(err)
	}
	for range 3 {
		if exp.ExportSpans(t.Context(), nil) == nil {
			t.Fatal("ExportSpans() = nil, want the exporter's error")
		}
	}
	if n := bytes.Count(buf.Bytes(), []byte("trace export failed")); n != 1 {
		t.Errorf("logged %d times, want once:\n%s", n, buf.String())
	}
	var rm metricdata.ResourceMetrics
	if err := reader.Collect(t.Context(), &rm); err != nil {
		t.Fatal(err)
	}
	sum, ok := rm.ScopeMetrics[0].Metrics[0].Data.(metricdata.Sum[int64])
	if !ok || sum.DataPoints[0].Value != 3 {
		t.Errorf("%s = %+v, want 3", MetricTraceExportFailures, rm.ScopeMetrics[0].Metrics[0].Data)
	}
}
