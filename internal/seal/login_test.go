package seal

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// fakeBao is OpenBao's Kubernetes login endpoint: it checks the role and
// the JWT, and hands out numbered tokens with a lease.
type fakeBao struct {
	logins atomic.Int32
	lease  int64
	fail   atomic.Bool
}

func (f *fakeBao) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/v1/auth/kubernetes/login" {
		http.NotFound(w, r)
		return
	}
	var in loginRequest
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil || in.Role != "lore-api" || in.JWT != "sa-jwt" {
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"errors":["permission denied"]}`))
		return
	}
	if f.fail.Load() {
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	n := f.logins.Add(1)
	_, _ = fmt.Fprintf(w, `{"auth":{"client_token":"bao-%d","lease_duration":%d}}`, n, f.lease)
}

type loginCounts struct {
	mu       sync.Mutex
	outcomes []string
}

func (c *loginCounts) OpenBaoLogin(outcome string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.outcomes = append(c.outcomes, outcome)
}

func newLogin(t *testing.T, bao *fakeBao, now *time.Time, m LoginMetrics) *KubernetesLogin {
	t.Helper()
	srv := httptest.NewServer(bao)
	t.Cleanup(srv.Close)
	jwt := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(jwt, []byte("sa-jwt\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	k, err := NewKubernetesLogin(&KubernetesLoginOptions{
		Address: srv.URL, Mount: "kubernetes", Role: "lore-api", JWTFile: jwt,
		HTTPClient: srv.Client(), Metrics: m, Now: func() time.Time { return *now },
	})
	if err != nil {
		t.Fatal(err)
	}
	return k
}

func TestKubernetesLoginKeepsAndRenewsItsToken(t *testing.T) {
	bao := &fakeBao{lease: 3600}
	now := time.Unix(1_700_000_000, 0)
	m := new(loginCounts)
	k := newLogin(t, bao, &now, m)

	tokens := make([]string, 0, 4)
	for _, step := range []time.Duration{0, 30 * time.Minute, 10 * time.Minute, time.Minute} {
		now = now.Add(step)
		tok, err := k.Token(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		tokens = append(tokens, tok)
	}
	// Logged in at 0; still young at 30m; past two thirds of an hour at
	// 40m, so logged in again; the new one is young at 41m.
	if want := []string{"bao-1", "bao-1", "bao-2", "bao-2"}; !slices.Equal(tokens, want) {
		t.Errorf("tokens = %v, want %v", tokens, want)
	}
	if err := k.Renew(t.Context()); err != nil {
		t.Fatal(err)
	}
	if tok, _ := k.Token(t.Context()); tok != "bao-3" {
		t.Errorf("Token() after Renew = %s, want a new login", tok)
	}
	if want := []string{LoginOK, LoginOK, LoginOK}; !slices.Equal(m.outcomes, want) {
		t.Errorf("logins counted = %v, want %v", m.outcomes, want)
	}
}

func TestKubernetesLoginOneAtATime(t *testing.T) {
	bao := &fakeBao{lease: 3600}
	now := time.Unix(1_700_000_000, 0)
	k := newLogin(t, bao, &now, nil)
	var wg sync.WaitGroup
	for range 16 {
		wg.Go(func() {
			if _, err := k.Token(t.Context()); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if n := bao.logins.Load(); n != 1 {
		t.Errorf("logins = %d for 16 callers at once, want 1", n)
	}
}

func TestKubernetesLoginFailureIsCountedAndTriedAgain(t *testing.T) {
	bao := &fakeBao{lease: 3600}
	bao.fail.Store(true)
	now := time.Unix(1_700_000_000, 0)
	m := new(loginCounts)
	k := newLogin(t, bao, &now, m)
	if _, err := k.Token(t.Context()); err == nil {
		t.Fatal("Token() with OpenBao failing = nil error, want one")
	}
	bao.fail.Store(false)
	if tok, err := k.Token(t.Context()); err != nil || tok != "bao-1" {
		t.Errorf("Token() once OpenBao is back = %q, %v, want bao-1", tok, err)
	}
	if want := []string{LoginFailed, LoginOK}; !slices.Equal(m.outcomes, want) {
		t.Errorf("logins counted = %v, want %v", m.outcomes, want)
	}
}

func TestTransitRouteHidesNames(t *testing.T) {
	for path, want := range map[string]string{
		"/v1/transit/encrypt/lore-tokens":   "/v1/{}/encrypt/{}",
		"/v1/auth/kubernetes-homelab/login": "/v1/auth/{}/login",
	} {
		req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, path, http.NoBody)
		if got := transitRoute(req); got != want {
			t.Errorf("transitRoute(%s) = %s, want %s", path, got, want)
		}
	}
}
