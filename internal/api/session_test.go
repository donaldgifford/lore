package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/donaldgifford/lore/internal/api/gen"
	"github.com/donaldgifford/lore/internal/auth"
	"github.com/donaldgifford/lore/internal/tokens"
)

const goodSession = "lore_sess_AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"

// fakeAuth answers for one session, goodSession, and one code, "good".
type fakeAuth struct {
	signInErr error
	signedOut []string
}

func (f *fakeAuth) SignIn(_ context.Context, in *auth.SignIn) (*auth.Session, error) {
	if f.signInErr != nil {
		return nil, f.signInErr
	}
	if in.Code != "good" {
		return nil, auth.ErrBadCode
	}
	return &auth.Session{ID: goodSession, ExpiresAt: time.Unix(1800000000, 0), Person: &auth.Person{ID: 7, Name: "Alice"}}, nil
}

func (*fakeAuth) Resolve(_ context.Context, id string) (*auth.Person, error) {
	if id != goodSession {
		return nil, auth.ErrNoSession
	}
	// The authorisation behind the session is gone.
	return nil, tokens.ErrRevoked
}

func (f *fakeAuth) SignOut(_ context.Context, id string) error {
	f.signedOut = append(f.signedOut, id)
	return nil
}

func do(t *testing.T, h http.Handler, method, path, bearer, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequestWithContext(t.Context(), method, path, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func problemCode(t *testing.T, rec *httptest.ResponseRecorder) string {
	t.Helper()
	var p gen.Problem
	if err := json.Unmarshal(rec.Body.Bytes(), &p); err != nil {
		t.Fatalf("decode problem %q: %v", rec.Body.String(), err)
	}
	return p.Code
}

// TestPublicOperationsMatchTheSpec: the operations that answer without a
// session are exactly the ones the document declares `security: []`.
func TestPublicOperationsMatchTheSpec(t *testing.T) {
	doc, err := gen.GetSpec()
	if err != nil {
		t.Fatalf("GetSpec() error = %v", err)
	}
	if len(doc.Security) == 0 {
		t.Fatal("the document has no top-level security: an operation would be public by default")
	}
	var public []string
	for _, item := range doc.Paths.Map() {
		for _, op := range item.Operations() {
			if op.Security != nil && len(*op.Security) == 0 {
				public = append(public, strings.ToUpper(op.OperationID[:1])+op.OperationID[1:])
			}
		}
	}
	slices.Sort(public)
	want := make([]string, 0, len(publicOperations))
	for id := range publicOperations {
		want = append(want, id)
	}
	slices.Sort(want)
	if !slices.Equal(public, want) {
		t.Errorf("operations with `security: []` = %v, publicOperations = %v: they must be the same set", public, want)
	}
}

func TestSessionIsRequired(t *testing.T) {
	h := NewServer(&Options{Auth: new(fakeAuth)}).Handler()
	for name, bearer := range map[string]string{"no bearer": "", "an unknown session": "lore_sess_nope"} {
		rec := do(t, h, http.MethodGet, "/api/v1/me", bearer, "")
		if rec.Code != http.StatusUnauthorized || problemCode(t, rec) != string(CodeUnauthenticated) {
			t.Errorf("GET /me with %s = %d %s, want 401 unauthenticated", name, rec.Code, rec.Body)
		}
	}
	// A session whose authorisation is gone answers like no session.
	rec := do(t, h, http.MethodGet, "/api/v1/me", goodSession, "")
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("GET /me with a revoked authorisation = %d, want 401", rec.Code)
	}
	if rec := do(t, NewServer(&Options{}).Handler(), http.MethodGet, "/api/v1/me", goodSession, ""); rec.Code != http.StatusUnauthorized {
		t.Errorf("GET /me with no sign-in configured = %d, want 401", rec.Code)
	}
	if rec := do(t, h, http.MethodGet, "/api/v1/meta", "", ""); rec.Code != http.StatusOK {
		t.Errorf("GET /meta without a session = %d, want 200", rec.Code)
	}
}

func TestCreateSession(t *testing.T) {
	const body = `{"code": "good", "code_verifier": "0123456789012345678901234567890123456789012", "redirect_uri": "https://lore.test/cb"}`
	fa := new(fakeAuth)
	h := NewServer(&Options{Auth: fa}).Handler()

	rec := do(t, h, http.MethodPost, "/api/v1/session", "", body)
	var got gen.Session
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if rec.Code != http.StatusCreated || got.SessionId != goodSession || got.User.Id != 7 || got.User.VisibleRepositories != nil {
		t.Errorf("POST /session = %d %+v, want 201 with the session", rec.Code, got)
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store", cc)
	}

	tests := []struct {
		name     string
		body     string
		err      error
		want     int
		wantCode Code
	}{
		{name: "a refused code", body: strings.Replace(body, "good", "spent", 1), want: http.StatusBadRequest, wantCode: CodeBadRequest},
		{
			name:     "no verifier",
			body:     `{"code": "good", "code_verifier": "", "redirect_uri": ""}`,
			want:     http.StatusBadRequest,
			wantCode: CodeBadRequest,
		},
		{name: "not on the list", body: body, err: auth.ErrNotAllowed, want: http.StatusForbidden, wantCode: CodeForbidden},
		{
			name:     "github down",
			body:     body,
			err:      errors.New("dial tcp: connection refused ghu_secret"),
			want:     http.StatusServiceUnavailable,
			wantCode: CodeUnavailable,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fa.signInErr = tt.err
			rec := do(t, h, http.MethodPost, "/api/v1/session", "", tt.body)
			if rec.Code != tt.want || problemCode(t, rec) != string(tt.wantCode) {
				t.Errorf("POST /session = %d %s, want %d %s", rec.Code, rec.Body, tt.want, tt.wantCode)
			}
			if strings.Contains(rec.Body.String(), "ghu_secret") || strings.Contains(rec.Body.String(), "list") {
				t.Errorf("the problem says more than it should: %s", rec.Body)
			}
		})
	}
}

func TestDeleteSession(t *testing.T) {
	fa := new(fakeAuth)
	h := NewServer(&Options{Auth: fa}).Handler()
	if rec := do(t, h, http.MethodDelete, "/api/v1/session", goodSession, ""); rec.Code != http.StatusNoContent {
		t.Errorf("DELETE /session = %d, want 204", rec.Code)
	}
	if rec := do(t, h, http.MethodDelete, "/api/v1/session", "", ""); rec.Code != http.StatusNoContent {
		t.Errorf("DELETE /session with no session = %d, want 204", rec.Code)
	}
	if !slices.Equal(fa.signedOut, []string{goodSession, ""}) {
		t.Errorf("sessions signed out = %q, want the bearer of each request", fa.signedOut)
	}
}
