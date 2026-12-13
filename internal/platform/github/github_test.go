package github_test

import (
	"bytes"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"golang.org/x/time/rate"

	"github.com/donaldgifford/lore/internal/platform/github"
)

// newServer serves mux as a GitHub Enterprise endpoint: REST under
// /api/v3/ and GraphQL at /api/graphql.
func newServer(t *testing.T, mux *http.ServeMux) string {
	t.Helper()
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv.URL + "/"
}

func newClient(t *testing.T, endpoint string) *github.Client {
	t.Helper()
	c, err := github.NewClient("tok", endpoint, github.WithRateLimit(rate.Inf, 1))
	if err != nil {
		t.Fatalf("NewClient() error = %v", err)
	}
	return c
}

func writeJSON(t *testing.T, w http.ResponseWriter, status int, body string) {
	t.Helper()
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if _, err := io.WriteString(w, body); err != nil {
		t.Errorf("write response: %v", err)
	}
}

func TestClientDoClassifiesErrors(t *testing.T) {
	tests := []struct {
		name   string
		status int
		header http.Header
		want   error
	}{
		{name: "401", status: http.StatusUnauthorized, want: github.ErrUnauthorized},
		{name: "403", status: http.StatusForbidden, want: github.ErrForbidden},
		{name: "404", status: http.StatusNotFound, want: github.ErrNotFound},
		{name: "422", status: http.StatusUnprocessableEntity, want: github.ErrUnprocessable},
		{
			name:   "429",
			status: http.StatusTooManyRequests,
			header: http.Header{"Retry-After": {"7"}},
			want:   github.ErrTransient,
		},
		{name: "500", status: http.StatusInternalServerError, want: github.ErrTransient},
		{name: "400", status: http.StatusBadRequest, want: github.ErrPermanent},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mux := http.NewServeMux()
			mux.HandleFunc("/api/v3/thing", func(w http.ResponseWriter, r *http.Request) {
				if got := r.Header.Get("Authorization"); got != "Bearer tok" {
					t.Errorf("Authorization = %q, want %q", got, "Bearer tok")
				}
				for k, v := range tt.header {
					w.Header()[k] = v
				}
				writeJSON(t, w, tt.status, `{"message":"nope"}`)
			})
			c := newClient(t, newServer(t, mux))
			_, err := c.Do(t.Context(), http.MethodGet, "thing", nil, nil, "")
			if !errors.Is(err, tt.want) {
				t.Fatalf("Do() error = %v, want it to wrap %v", err, tt.want)
			}
			if got := github.Message(err); got != "nope" {
				t.Errorf("Message() = %q, want %q", got, "nope")
			}
			if tt.status == http.StatusTooManyRequests {
				rl, ok := errors.AsType[*github.RateLimitedError](err)
				if !ok || rl.RetryAfter != 7*time.Second || !rl.Secondary {
					t.Errorf("Do() error = %#v, want a secondary RateLimitedError with RetryAfter 7s", err)
				}
			}
		})
	}
}

func TestClientDoDecodesAndPages(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v3/things", func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Accept"); got != "application/vnd.test" {
			t.Errorf("Accept = %q, want the override", got)
		}
		w.Header().Set("Link", `<http://x/api/v3/things?page=2>; rel="next"`)
		writeJSON(t, w, http.StatusOK, `{"name":"a"}`)
	})
	c := newClient(t, newServer(t, mux))
	var out struct {
		Name string `json:"name"`
	}
	resp, err := c.Do(t.Context(), http.MethodGet, "/things", nil, &out, "application/vnd.test")
	if err != nil {
		t.Fatalf("Do() error = %v", err)
	}
	if out.Name != "a" || resp.NextPage != 2 {
		t.Errorf("Do() = %+v, NextPage %d, want name a and NextPage 2", out, resp.NextPage)
	}
}

func TestClientGraphQL(t *testing.T) {
	tests := []struct {
		name     string
		body     string
		wantErr  error
		wantName string
	}{
		{name: "data", body: `{"data":{"node":{"name":"a"}}}`, wantName: "a"},
		{
			name:    "not found",
			body:    `{"data":{"node":null},"errors":[{"type":"NOT_FOUND","message":"Could not resolve"}]}`,
			wantErr: github.ErrNotFound,
		},
		{
			name:    "rate limited",
			body:    `{"errors":[{"type":"RATE_LIMITED","message":"slow down"}]}`,
			wantErr: github.ErrTransient,
		},
		{name: "other error", body: `{"errors":[{"type":"FORBIDDEN","message":"no"}]}`, wantErr: github.ErrPermanent},
		{
			name:     "partial data with errors",
			body:     `{"data":{"node":{"name":"b"}},"errors":[{"type":"FORBIDDEN","message":"field"}]}`,
			wantErr:  github.ErrPermanent,
			wantName: "b",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mux := http.NewServeMux()
			mux.HandleFunc("/api/graphql", func(w http.ResponseWriter, r *http.Request) {
				var req struct {
					Query     string         `json:"query"`
					Variables map[string]any `json:"variables"`
				}
				if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
					t.Errorf("decode request: %v", err)
				}
				if req.Query != "query { node }" || req.Variables["id"] != "x" {
					t.Errorf("request = %+v, want the query and variables", req)
				}
				writeJSON(t, w, http.StatusOK, tt.body)
			})
			c := newClient(t, newServer(t, mux))
			var out struct {
				Node struct {
					Name string `json:"name"`
				} `json:"node"`
			}
			err := c.GraphQL(t.Context(), "query { node }", map[string]any{"id": "x"}, &out)
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("GraphQL() error = %v, want %v", err, tt.wantErr)
			}
			if out.Node.Name != tt.wantName {
				t.Errorf("GraphQL() node name = %q, want %q", out.Node.Name, tt.wantName)
			}
		})
	}
}

func TestClientReadRateLimit(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v3/rate_limit", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Date", "Sat, 12 Dec 2026 10:00:00 GMT")
		writeJSON(t, w, http.StatusOK, `{"resources":{
			"core":{"limit":5000,"remaining":4990,"reset":1797069600},
			"graphql":{"limit":5000,"remaining":4000,"reset":1797069600}}}`)
	})
	c := newClient(t, newServer(t, mux))
	got, err := c.ReadRateLimit(t.Context())
	if err != nil {
		t.Fatalf("ReadRateLimit() error = %v", err)
	}
	if r := got.Resources[github.ResourceCore]; r.Limit != 5000 || r.Remaining != 4990 {
		t.Errorf("core = %+v, want 4990 of 5000", r)
	}
	if r := got.Resources[github.ResourceGraphQL]; r.Remaining != 4000 {
		t.Errorf("graphql remaining = %d, want 4000", r.Remaining)
	}
	if want := time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC); !got.ObservedAt.Equal(want) {
		t.Errorf("ObservedAt = %v, want %v (the Date header)", got.ObservedAt, want)
	}
}

func testKey(t *testing.T) []byte {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})
}

func newAppClient(t *testing.T, endpoint string) *github.AppClient {
	t.Helper()
	c, err := github.NewAppClient(1, testKey(t), endpoint, github.WithAppRateLimit(rate.Inf, 1))
	if err != nil {
		t.Fatalf("NewAppClient() error = %v", err)
	}
	return c
}

func TestAppClientMint(t *testing.T) {
	read := map[string]string{"pull_requests": "read", "metadata": "read"}
	tests := []struct {
		name    string
		status  int
		body    string
		perms   map[string]string
		wantErr error
		wantTok string
	}{
		{
			name:    "minted",
			status:  http.StatusCreated,
			body:    `{"token":"ghs_x","expires_at":"2026-12-12T11:00:00Z"}`,
			perms:   read,
			wantTok: "ghs_x",
		},
		{
			name:    "permission refused",
			status:  http.StatusUnprocessableEntity,
			body:    `{"message":"bad perms"}`,
			perms:   read,
			wantErr: github.ErrTokenPermissions,
		},
		{
			name:    "installation gone",
			status:  http.StatusNotFound,
			body:    `{"message":"Not Found"}`,
			perms:   read,
			wantErr: github.ErrInstallationGone,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mux := http.NewServeMux()
			mux.HandleFunc(
				"POST /api/v3/app/installations/7/access_tokens",
				func(w http.ResponseWriter, r *http.Request) {
					if !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ey") {
						t.Errorf("Authorization = %q, want an App JWT", r.Header.Get("Authorization"))
					}
					var req struct {
						Permissions   map[string]string `json:"permissions"`
						RepositoryIDs []int64           `json:"repository_ids"`
					}
					if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
						t.Errorf("decode request: %v", err)
					}
					if req.Permissions["pull_requests"] != "read" || len(req.RepositoryIDs) != 0 {
						t.Errorf("request = %+v, want read permissions and no repository filter", req)
					}
					writeJSON(t, w, tt.status, tt.body)
				},
			)
			c := newAppClient(t, newServer(t, mux))
			tok, exp, err := c.Mint(t.Context(), 7, tt.perms, nil)
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("Mint() error = %v, want %v", err, tt.wantErr)
			}
			if tok != tt.wantTok {
				t.Errorf("Mint() token = %q, want %q", tok, tt.wantTok)
			}
			if tt.wantTok != "" && exp.IsZero() {
				t.Error("Mint() expiry is zero")
			}
		})
	}
}

func TestAppClientMintRefusesUnscoped(t *testing.T) {
	c := newAppClient(t, "")
	if _, _, err := c.Mint(t.Context(), 7, nil, nil); err == nil {
		t.Error("Mint() with no permissions error = nil, want a refusal")
	}
	if _, _, err := c.Mint(t.Context(), 0, map[string]string{"metadata": "read"}, nil); err == nil {
		t.Error("Mint() with no installation error = nil, want a refusal")
	}
}

func TestAppClientListInstallationsPages(t *testing.T) {
	mux := http.NewServeMux()
	var endpoint string
	mux.HandleFunc("GET /api/v3/app/installations", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("page") == "2" {
			writeJSON(
				t,
				w,
				http.StatusOK,
				`[{"id":2,"account":{"login":"b","id":20,"type":"Organization"},"repository_selection":"selected"}]`,
			)
			return
		}
		w.Header().Set("Link", fmt.Sprintf(`<%sapi/v3/app/installations?page=2>; rel="next"`, endpoint))
		writeJSON(
			t,
			w,
			http.StatusOK,
			`[{"id":1,"account":{"login":"a","id":10,"type":"User"},"repository_selection":"all"}]`,
		)
	})
	endpoint = newServer(t, mux)
	got, err := newAppClient(t, endpoint).ListInstallations(t.Context())
	if err != nil {
		t.Fatalf("ListInstallations() error = %v", err)
	}
	if len(got) != 2 || got[0].Account != "a" || got[1].AccountType != "Organization" ||
		got[1].RepositorySelection != "selected" {
		t.Errorf("ListInstallations() = %+v, want both pages", got)
	}
}

func TestAppClientHookDeliveries(t *testing.T) {
	mux := http.NewServeMux()
	var redelivered bytes.Buffer
	mux.HandleFunc("GET /api/v3/app/hook/deliveries", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(t, w, http.StatusOK, `[
			{"id":11,"guid":"g-1","status_code":502,"status":"Bad Gateway","event":"pull_request","action":"opened","installation_id":7,"repository_id":3},
			{"id":10,"guid":"g-0","status_code":202,"status":"Accepted","event":"push"}]`)
	})
	mux.HandleFunc("POST /api/v3/app/hook/deliveries/11/attempts", func(w http.ResponseWriter, _ *http.Request) {
		redelivered.WriteString("11")
		writeJSON(t, w, http.StatusAccepted, `{}`)
	})
	c := newAppClient(t, newServer(t, mux))
	got, next, err := c.ListHookDeliveries(t.Context(), "", 100)
	if err != nil {
		t.Fatalf("ListHookDeliveries() error = %v", err)
	}
	if len(got) != 2 || got[0].OK() || !got[1].OK() || got[0].GUID != "g-1" || next != "" {
		t.Errorf("ListHookDeliveries() = %+v, next %q", got, next)
	}
	if err := c.RedeliverHook(t.Context(), got[0].ID); err != nil {
		t.Fatalf("RedeliverHook() error = %v", err)
	}
	if redelivered.String() != "11" {
		t.Errorf("redelivered = %q, want 11", redelivered.String())
	}
}
