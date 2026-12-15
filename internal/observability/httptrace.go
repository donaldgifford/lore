package observability

import (
	"net/http"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"
)

// TracerName is the instrumentation scope of lore's own spans.
const TracerName = "github.com/donaldgifford/lore"

// Span attribute keys, from the OpenTelemetry HTTP conventions. url.full,
// url.path and url.query are deliberately never set: in lore a path
// names repositories and people.
const (
	attrMethod     = attribute.Key("http.request.method")
	attrRoute      = attribute.Key("http.route")
	attrStatus     = attribute.Key("http.response.status_code")
	attrPeer       = attribute.Key("server.address")
	attrPeerSystem = attribute.Key("peer.service")
)

// Tracer returns lore's tracer from the global provider.
func Tracer() trace.Tracer { return otel.Tracer(TracerName) }

// ServerSpans continues the caller's trace from its traceparent header,
// or starts one, and serves next inside a server span. The span is named
// by route when route is not empty. Otherwise it is "HTTP <method>"
// until NameServerSpan names it from the pattern the mux chose: a
// handler mounted below a mux cannot see the pattern from outside it.
func ServerSpans(route string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := otel.GetTextMapPropagator().Extract(r.Context(), propagation.HeaderCarrier(r.Header))
		name := "HTTP " + r.Method
		if route != "" {
			name = r.Method + " " + route
		}
		ctx, span := Tracer().Start(ctx, name,
			trace.WithSpanKind(trace.SpanKindServer),
			trace.WithAttributes(attrMethod.String(r.Method)))
		defer span.End()
		sw := &spanWriter{ResponseWriter: w, status: http.StatusOK}
		if route != "" {
			span.SetAttributes(attrRoute.String(route))
		}
		next.ServeHTTP(sw, r.WithContext(ctx))
		span.SetAttributes(attrStatus.Int(sw.status))
		if sw.status >= http.StatusInternalServerError {
			span.SetStatus(codes.Error, http.StatusText(sw.status))
		}
	})
}

// NameServerSpan names the server span in ctx after the route pattern
// that served it, "GET /api/v1/inbox", never the path.
func NameServerSpan(r *http.Request, pattern string) {
	if pattern == "" {
		return
	}
	span := trace.SpanFromContext(r.Context())
	span.SetName(pattern)
	span.SetAttributes(attrRoute.String(pattern))
}

type spanWriter struct {
	http.ResponseWriter

	status int
}

func (w *spanWriter) WriteHeader(status int) {
	w.status = status
	w.ResponseWriter.WriteHeader(status)
}

// Unwrap lets http.ResponseController reach the underlying writer.
func (w *spanWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// ClientTransport records a client span for each request base sends. peer
// is peer.service ("github", "openbao"). route turns a request into its
// template, the span's name and http.route, so that no name in the path
// reaches a span; with a nil route the span has the method alone. The
// traceparent header is sent only when propagate is set: lore does not
// hand its trace ids to GitHub.
func ClientTransport(base http.RoundTripper, peer string, route func(*http.Request) string, propagate bool) http.RoundTripper {
	if base == nil {
		base = http.DefaultTransport
	}
	return &clientTransport{base: base, peer: peer, route: route, propagate: propagate}
}

type clientTransport struct {
	base      http.RoundTripper
	peer      string
	route     func(*http.Request) string
	propagate bool
}

func (t *clientTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	name := t.peer + " " + req.Method
	attrs := []attribute.KeyValue{
		attrMethod.String(req.Method), attrPeerSystem.String(t.peer), attrPeer.String(req.URL.Hostname()),
	}
	if t.route != nil {
		r := t.route(req)
		name += " " + r
		attrs = append(attrs, attrRoute.String(r))
	}
	ctx, span := Tracer().Start(req.Context(), name,
		trace.WithSpanKind(trace.SpanKindClient), trace.WithAttributes(attrs...))
	defer span.End()
	if t.propagate {
		req = req.Clone(ctx)
		otel.GetTextMapPropagator().Inject(ctx, propagation.HeaderCarrier(req.Header))
	} else {
		req = req.WithContext(ctx)
	}
	resp, err := t.base.RoundTrip(req)
	if err != nil {
		span.SetStatus(codes.Error, "transport error")
		return nil, err
	}
	span.SetAttributes(attrStatus.Int(resp.StatusCode))
	if resp.StatusCode >= http.StatusInternalServerError {
		span.SetStatus(codes.Error, http.StatusText(resp.StatusCode))
	}
	return resp, nil
}
