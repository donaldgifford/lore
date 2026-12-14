package observability_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/donaldgifford/lore/internal/observability"
)

func TestNewMeterProviderExportsNamesAsWritten(t *testing.T) {
	mp, handler, err := observability.NewMeterProvider()
	if err != nil {
		t.Fatalf("NewMeterProvider() error = %v", err)
	}
	t.Cleanup(func() {
		if err := mp.Shutdown(t.Context()); err != nil {
			t.Errorf("Shutdown() error = %v", err)
		}
	})
	counter, err := mp.Meter("lore").Int64Counter("lore_example_total")
	if err != nil {
		t.Fatalf("Int64Counter() error = %v", err)
	}
	counter.Add(t.Context(), 1)

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/metrics", http.NoBody))
	body, err := io.ReadAll(rec.Body)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}
	got := string(body)
	if !strings.Contains(got, "lore_example_total 1") {
		t.Errorf("metrics body lacks lore_example_total 1:\n%s", got)
	}
	if strings.Contains(got, "lore_example_total_total") {
		t.Errorf("exporter added a suffix:\n%s", got)
	}
	if !strings.Contains(got, "go_goroutines") {
		t.Errorf("metrics body lacks the Go collector")
	}
}
