package observability

import (
	"bytes"
	"encoding/json"
	"testing"

	"go.opentelemetry.io/otel/trace"
)

func TestLoggerWritesTheTrace(t *testing.T) {
	sc := trace.NewSpanContext(trace.SpanContextConfig{
		TraceID:    trace.TraceID{1, 2, 3},
		SpanID:     trace.SpanID{4, 5, 6},
		TraceFlags: trace.FlagsSampled,
	})
	tests := []struct {
		name      string
		inSpan    bool
		wantTrace string
		wantSpan  string
	}{
		{name: "inside a span", inSpan: true, wantTrace: sc.TraceID().String(), wantSpan: sc.SpanID().String()},
		{name: "outside a span"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var buf bytes.Buffer
			log, err := NewLogger(&buf, "info")
			if err != nil {
				t.Fatal(err)
			}
			ctx := t.Context()
			if tt.inSpan {
				ctx = trace.ContextWithSpanContext(ctx, sc)
			}
			log.With("role", "api").InfoContext(ctx, "hello")

			var line map[string]any
			if err := json.Unmarshal(buf.Bytes(), &line); err != nil {
				t.Fatal(err)
			}
			if got, _ := line[FieldTraceID].(string); got != tt.wantTrace {
				t.Errorf("trace_id = %q, want %q", got, tt.wantTrace)
			}
			if got, _ := line[FieldSpanID].(string); got != tt.wantSpan {
				t.Errorf("span_id = %q, want %q", got, tt.wantSpan)
			}
			if line["role"] != "api" {
				t.Errorf("role = %v, want the attribute kept through With", line["role"])
			}
		})
	}
}
