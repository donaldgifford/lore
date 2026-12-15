package observability

import (
	"slices"
	"testing"

	"go.opentelemetry.io/otel"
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
