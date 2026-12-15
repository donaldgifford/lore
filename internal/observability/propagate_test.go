package observability

import (
	"context"
	"testing"

	"go.opentelemetry.io/otel/trace"
)

func TestTraceparentRoundTrip(t *testing.T) {
	const tp = "00-0af7651916cd43dd8448eb211c80319c-b7ad6b7169203331-01"
	ctx := ContextWithParent(context.Background(), tp)
	if got := Traceparent(ctx); got != tp {
		t.Errorf("Traceparent(ContextWithParent(%s)) = %s", tp, got)
	}
	if got := Traceparent(context.Background()); got != "" {
		t.Errorf("Traceparent(no span) = %q, want empty", got)
	}
	if got := ContextWithParent(context.Background(), "not a traceparent"); trace.SpanContextFromContext(got).IsValid() {
		t.Error("a malformed traceparent gave a parent")
	}
	if _, ok := Link(ctx, tp); !ok {
		t.Error("Link() of a valid traceparent = false")
	}
	if _, ok := Link(context.Background(), ""); ok {
		t.Error("Link(\"\") = true")
	}
}
