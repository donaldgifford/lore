package seal

import (
	"encoding/json"
	"errors"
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

// bao is OpenBao with both doors: Kubernetes login hands out tokens
// with a lease, and transit takes a token that is neither revoked nor
// past its lease.
type bao struct {
	mu     sync.Mutex
	now    *time.Time
	lease  time.Duration
	issued map[string]time.Time
	logins int
	refuse bool // refuse every token: a policy taken away
}

func (b *bao) allow(token string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	expires, ok := b.issued[token]
	return ok && !b.refuse && b.now.Before(expires)
}

func (b *bao) revokeAll() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.issued = map[string]time.Time{}
}

func (b *bao) login(w http.ResponseWriter, r *http.Request) {
	var in loginRequest
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil || in.JWT != "sa-jwt" || in.Role != "lore-api" {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.logins++
	token := fmt.Sprintf("s.login-%d", b.logins)
	b.issued[token] = b.now.Add(b.lease)
	_, _ = fmt.Fprintf(w, `{"auth":{"client_token":%q,"lease_duration":%d}}`, token, int(b.lease.Seconds()))
}

func TestTransitWithKubernetesLogin(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	b := &bao{now: &now, lease: time.Hour, issued: map[string]time.Time{}}
	mux := transitMux(t, b.allow)
	mux.HandleFunc("POST /v1/auth/kubernetes/login", b.login)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	jwt := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(jwt, []byte("sa-jwt"), 0o600); err != nil {
		t.Fatal(err)
	}
	m := new(loginCounts)
	login, err := NewKubernetesLogin(&KubernetesLoginOptions{
		Address: srv.URL, Mount: "kubernetes", Role: "lore-api", JWTFile: jwt,
		HTTPClient: srv.Client(), Metrics: m, Now: func() time.Time { return now },
	})
	if err != nil {
		t.Fatal(err)
	}
	tr, err := NewTransit(&TransitOptions{Address: srv.URL, Mount: "transit", Key: "lore-tokens", Token: login, HTTPClient: srv.Client()})
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	seal := func() error {
		t.Helper()
		_, err := tr.Seal(ctx, []byte("ghu_secret"), []byte("user:7:access"))
		return err
	}

	if err := seal(); err != nil || b.logins != 1 {
		t.Fatalf("first seal = %v after %d logins, want one login and success", err, b.logins)
	}
	// Two thirds of the lease on, the next request logs in first: the
	// token never reaches its expiry.
	now = now.Add(41 * time.Minute)
	if err := seal(); err != nil || b.logins != 2 {
		t.Errorf("seal past two thirds of the lease = %v after %d logins, want a new login and success", err, b.logins)
	}
	// A token that expired early, or was revoked, costs no failed
	// request: the 403 logs in again and the request goes through.
	b.revokeAll()
	if err := seal(); err != nil || b.logins != 3 {
		t.Errorf("seal with a revoked token = %v after %d logins, want a new login and success", err, b.logins)
	}
	// With every token refused, the second 403 is reported.
	b.refuse = true
	var status *StatusError
	if err := seal(); !errors.As(err, &status) || status.Status != http.StatusForbidden {
		t.Errorf("seal with every token refused = %v, want the second 403", err)
	}
	if want := []string{LoginOK, LoginOK, LoginOK, LoginOK}; !slices.Equal(m.outcomes, want) {
		t.Errorf("logins counted = %v, want %v", m.outcomes, want)
	}
}
