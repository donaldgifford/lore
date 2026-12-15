package observability

import (
	"context"

	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"
)

// w3c is the propagator used to keep a trace in a database row or a
// workflow input. It is fixed to W3C trace context, whatever the global
// propagator is, because what it writes is stored.
var w3c = propagation.TraceContext{}

// Traceparent is the W3C traceparent of the span in ctx, or "" when ctx
// carries none: to be stored and continued later by ContextWithParent.
func Traceparent(ctx context.Context) string {
	if !trace.SpanContextFromContext(ctx).IsValid() {
		return ""
	}
	c := propagation.MapCarrier{}
	w3c.Inject(ctx, c)
	return c["traceparent"]
}

// ContextWithParent returns ctx carrying traceparent as its remote parent,
// so that the next span started from it continues that trace. A malformed
// or empty traceparent leaves ctx as it was.
func ContextWithParent(ctx context.Context, traceparent string) context.Context {
	if traceparent == "" {
		return ctx
	}
	return w3c.Extract(ctx, propagation.MapCarrier{"traceparent": traceparent})
}

// Link is a span link to the trace traceparent names, and false when it
// names none.
func Link(ctx context.Context, traceparent string) (trace.Link, bool) {
	sc := trace.SpanContextFromContext(ContextWithParent(ctx, traceparent))
	if !sc.IsValid() {
		return trace.Link{}, false
	}
	return trace.Link{SpanContext: sc}, true
}
