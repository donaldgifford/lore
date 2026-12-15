package observability

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/propagation"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
)

// recordSpans installs a recording tracer provider for one test.
func recordSpans(t *testing.T) *tracetest.SpanRecorder {
	t.Helper()
	rec := tracetest.NewSpanRecorder()
	prev := otel.GetTracerProvider()
	otel.SetTracerProvider(sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(rec)))
	otel.SetTextMapPropagator(propagation.TraceContext{})
	t.Cleanup(func() { otel.SetTracerProvider(prev) })
	return rec
}

func TestServerSpansContinueTheTraceAndHideThePath(t *testing.T) {
	rec := recordSpans(t)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /repos/{owner}", func(http.ResponseWriter, *http.Request) {})
	h := ServerSpans("", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r = r.WithContext(r.Context())
		mux.ServeHTTP(w, r)
		NameServerSpan(r, r.Pattern)
	}))
	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/repos/secret-org?q=private", http.NoBody)
	req.Header.Set("traceparent", "00-0af7651916cd43dd8448eb211c80319c-b7ad6b7169203331-01")
	h.ServeHTTP(httptest.NewRecorder(), req)

	spans := rec.Ended()
	if len(spans) != 1 {
		t.Fatalf("spans = %d, want 1", len(spans))
	}
	s := spans[0]
	if s.Name() != "GET /repos/{owner}" {
		t.Errorf("span name = %q, want the pattern", s.Name())
	}
	if got := s.SpanContext().TraceID().String(); got != "0af7651916cd43dd8448eb211c80319c" {
		t.Errorf("trace id = %s, want the caller's", got)
	}
	for _, a := range s.Attributes() {
		if strings.Contains(a.Value.String(), "secret") || strings.Contains(a.Value.String(), "private") {
			t.Errorf("attribute %s = %q holds the path or query", a.Key, a.Value.String())
		}
	}
}

func TestClientTransportNamesByRoute(t *testing.T) {
	rec := recordSpans(t)
	var gotParent string
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		gotParent = r.Header.Get("traceparent")
	}))
	t.Cleanup(srv.Close)
	tests := []struct {
		name      string
		propagate bool
	}{
		{name: "github", propagate: false},
		{name: "openbao", propagate: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := &http.Client{Transport: ClientTransport(srv.Client().Transport, tt.name,
				func(*http.Request) string { return "/repos/{}" }, tt.propagate)}
			req, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, srv.URL+"/repos/secret-org", http.NoBody)
			resp, err := c.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			_ = resp.Body.Close()
			if (gotParent != "") != tt.propagate {
				t.Errorf("traceparent sent = %q, want sent %t", gotParent, tt.propagate)
			}
			spans := rec.Ended()
			s := spans[len(spans)-1]
			if s.Name() != tt.name+" GET /repos/{}" {
				t.Errorf("span name = %q", s.Name())
			}
			for _, a := range s.Attributes() {
				if strings.Contains(a.Value.String(), "secret") {
					t.Errorf("attribute %s = %q holds the path", a.Key, a.Value.String())
				}
			}
		})
	}
}
