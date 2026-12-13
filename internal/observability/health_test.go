package observability_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/donaldgifford/lore/internal/observability"
)

func TestHealthHandler(t *testing.T) {
	errDown := errors.New("down")
	down := []observability.Check{{Name: "db", Check: func(context.Context) error { return errDown }}}
	up := []observability.Check{{Name: "db", Check: func(context.Context) error { return nil }}}
	tests := []struct {
		name   string
		checks []observability.Check
		path   string
		want   int
		body   string
	}{
		{name: "healthz ignores checks", checks: down, path: "/healthz", want: http.StatusOK, body: "ok"},
		{name: "readyz with no checks", path: "/readyz", want: http.StatusOK, body: "ok"},
		{name: "readyz passing", checks: up, path: "/readyz", want: http.StatusOK, body: "ok"},
		{
			name: "readyz failing names the check", checks: down, path: "/readyz",
			want: http.StatusServiceUnavailable, body: "db: down",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := observability.NewHealth()
			for _, c := range tt.checks {
				h.Add(c)
			}
			rec := httptest.NewRecorder()
			h.Handler().ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, tt.path, http.NoBody))
			if rec.Code != tt.want {
				t.Errorf("GET %s = %d, want %d", tt.path, rec.Code, tt.want)
			}
			if !strings.Contains(rec.Body.String(), tt.body) {
				t.Errorf("GET %s body = %q, want it to contain %q", tt.path, rec.Body.String(), tt.body)
			}
		})
	}
}

func TestNewLogger(t *testing.T) {
	for _, level := range []string{"", "debug", "INFO", "warn", "warning", "error"} {
		if _, err := observability.NewLogger(t.Output(), level); err != nil {
			t.Errorf("NewLogger(%q) error = %v", level, err)
		}
	}
	if _, err := observability.NewLogger(t.Output(), "loud"); err == nil {
		t.Error(`NewLogger("loud") error = nil, want an error`)
	}
}
