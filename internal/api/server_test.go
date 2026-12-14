package api_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	apispec "github.com/donaldgifford/lore/api"
	"github.com/donaldgifford/lore/internal/api"
	"github.com/donaldgifford/lore/internal/api/gen"
)

func newHandler(t *testing.T) http.Handler {
	t.Helper()
	return api.NewServer(&api.Options{Build: api.Build{Version: "v1.2.3", Commit: "abc", Date: "now"}}).Handler()
}

func get(t *testing.T, h http.Handler, path string, header http.Header) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, path, http.NoBody)
	for k, v := range header {
		req.Header[k] = v
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestGetMeta(t *testing.T) {
	rec := get(t, newHandler(t), "/api/v1/meta", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/meta = %d, want 200", rec.Code)
	}
	var got gen.Meta
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if want := (gen.Meta{Version: "v1.2.3", Commit: "abc", BuiltAt: "now"}); got != want {
		t.Errorf("GET /api/v1/meta = %+v, want %+v", got, want)
	}
	if rec.Header().Get("X-Request-Id") == "" {
		t.Error("response has no X-Request-Id")
	}
}

func TestUnknownPathIsAProblem(t *testing.T) {
	rec := get(t, newHandler(t), "/api/v1/nope", http.Header{"X-Request-Id": {"client-id-123"}})
	if rec.Code != http.StatusNotFound {
		t.Fatalf("GET /api/v1/nope = %d, want 404", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/problem+json" {
		t.Errorf("Content-Type = %q, want application/problem+json", ct)
	}
	var got gen.Problem
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if got.Code != string(api.CodeNotFound) || got.Status != http.StatusNotFound {
		t.Errorf("problem = %+v, want code not_found and status 404", got)
	}
	if got.RequestId == nil || *got.RequestId != "client-id-123" {
		t.Errorf("problem request_id = %v, want the client's id", got.RequestId)
	}
}

func TestMalformedRequestIDIsReplaced(t *testing.T) {
	rec := get(t, newHandler(t), "/api/v1/meta", http.Header{"X-Request-Id": {"bad id\nwith newline"}})
	got := rec.Header().Get("X-Request-Id")
	if got == "" || strings.ContainsAny(got, " \n") {
		t.Errorf("X-Request-Id = %q, want a generated id", got)
	}
}

func TestServesTheSpec(t *testing.T) {
	rec := get(t, newHandler(t), "/api/v1/openapi.yaml", nil)
	if rec.Code != http.StatusOK || rec.Body.String() != string(apispec.Spec) {
		t.Errorf("GET /api/v1/openapi.yaml = %d, want the embedded document byte for byte", rec.Code)
	}
}
