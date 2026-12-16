package seal

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"
)

// TokenSource gives the OpenBao token a transit request carries.
type TokenSource interface {
	// Token returns the token to send.
	Token(ctx context.Context) (string, error)
	// Renew is called once when OpenBao refuses a token with 403: it
	// gets a fresh one, by logging in again or reading the file again.
	Renew(ctx context.Context) error
}

// TokenFunc is a TokenSource that calls a function for every request:
// a token file an agent renews in place, read each time. Renew does
// nothing, since the next Token reads the file again.
type TokenFunc func() (string, error)

// Token implements TokenSource.
func (f TokenFunc) Token(context.Context) (string, error) { return f() }

// Renew implements TokenSource.
func (TokenFunc) Renew(context.Context) error { return nil }

// LoginMetrics is what a KubernetesLogin records. *observability.Metrics
// implements it.
type LoginMetrics interface {
	// OpenBaoLogin counts a login by its outcome: LoginOK or LoginFailed.
	OpenBaoLogin(outcome string)
}

// The outcomes a login is counted by.
const (
	LoginOK     = "ok"
	LoginFailed = "failed"
)

type nopLoginMetrics struct{}

func (nopLoginMetrics) OpenBaoLogin(string) {}

// KubernetesLoginOptions are how the api role logs in to OpenBao as
// itself.
type KubernetesLoginOptions struct {
	// Address is OpenBao's base URL.
	Address string
	// Mount is the Kubernetes auth method's mount path, and Role the
	// OpenBao role to log in as.
	Mount string
	Role  string
	// JWTFile holds the pod's projected ServiceAccount token. It is read
	// at every login, since the kubelet rotates it.
	JWTFile string
	// HTTPClient calls OpenBao: the same client the transit calls use.
	HTTPClient *http.Client
	// Metrics may be nil.
	Metrics LoginMetrics
	// Now is the clock, replaced in tests.
	Now func() time.Time
}

// KubernetesLogin is a TokenSource that logs in to OpenBao's Kubernetes
// auth method with the pod's ServiceAccount token, keeps the OpenBao
// token it gets, and logs in again once two thirds of the token's life
// have passed. One login runs at a time: the callers that arrive during
// one wait for it.
type KubernetesLogin struct {
	url     string
	role    string
	jwtFile string
	http    *http.Client
	metrics LoginMetrics
	now     func() time.Time

	mu      sync.Mutex
	token   string
	renewAt time.Time
}

var _ TokenSource = (*KubernetesLogin)(nil)

// NewKubernetesLogin returns a KubernetesLogin. It does not log in: the
// first Token does.
func NewKubernetesLogin(opts *KubernetesLoginOptions) (*KubernetesLogin, error) {
	if opts.Address == "" || opts.Mount == "" || opts.Role == "" || opts.JWTFile == "" {
		return nil, errors.New("kubernetes login needs an address, a mount, a role and a jwt file")
	}
	k := &KubernetesLogin{
		url:     strings.TrimRight(opts.Address, "/") + "/v1/auth/" + strings.Trim(opts.Mount, "/") + "/login",
		role:    opts.Role,
		jwtFile: opts.JWTFile,
		http:    opts.HTTPClient,
		metrics: opts.Metrics,
		now:     opts.Now,
	}
	if k.http == nil {
		k.http = &http.Client{Timeout: transitTimeout}
	}
	if k.metrics == nil {
		k.metrics = nopLoginMetrics{}
	}
	if k.now == nil {
		k.now = time.Now
	}
	return k, nil
}

// Token implements TokenSource: the token it holds, or a new one when it
// holds none or two thirds of its life have passed.
func (k *KubernetesLogin) Token(ctx context.Context) (string, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.token != "" && k.now().Before(k.renewAt) {
		return k.token, nil
	}
	if err := k.login(ctx); err != nil {
		return "", err
	}
	return k.token, nil
}

// Renew implements TokenSource: it logs in again whatever the token's
// age, since OpenBao has refused it.
func (k *KubernetesLogin) Renew(ctx context.Context) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.login(ctx)
}

type loginRequest struct {
	Role string `json:"role"`
	JWT  string `json:"jwt"`
}

type loginResponse struct {
	Auth *struct {
		ClientToken   string `json:"client_token"`
		LeaseDuration int64  `json:"lease_duration"`
	} `json:"auth"`
	Errors []string `json:"errors"`
}

// login runs with k.mu held. A failure keeps no token, so the next call
// tries again.
func (k *KubernetesLogin) login(ctx context.Context) error {
	k.token = ""
	token, ttl, err := k.post(ctx)
	if err != nil {
		k.metrics.OpenBaoLogin(LoginFailed)
		return err
	}
	k.metrics.OpenBaoLogin(LoginOK)
	k.token = token
	// A token with no lease never expires; it is still renewed now and
	// then, on the next 403 at the latest.
	if ttl <= 0 {
		ttl = time.Hour
	}
	k.renewAt = k.now().Add(ttl * 2 / 3)
	return nil
}

func (k *KubernetesLogin) post(ctx context.Context) (string, time.Duration, error) {
	jwt, err := os.ReadFile(k.jwtFile)
	if err != nil {
		return "", 0, fmt.Errorf("openbao login: read jwt: %w", err)
	}
	body, err := json.Marshal(loginRequest{Role: k.role, JWT: strings.TrimSpace(string(jwt))})
	if err != nil {
		return "", 0, fmt.Errorf("openbao login: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, k.url, bytes.NewReader(body))
	if err != nil {
		return "", 0, fmt.Errorf("openbao login: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := k.http.Do(req)
	if err != nil {
		return "", 0, fmt.Errorf("openbao login: %w", err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxTransitBody))
	if err != nil {
		return "", 0, fmt.Errorf("openbao login: read answer: %w", err)
	}
	var out loginResponse
	decodeErr := json.Unmarshal(raw, &out)
	if resp.StatusCode != http.StatusOK {
		return "", 0, &StatusError{Op: "login", Status: resp.StatusCode, Messages: out.Errors}
	}
	if decodeErr != nil {
		return "", 0, fmt.Errorf("openbao login: decode answer: %w", decodeErr)
	}
	if out.Auth == nil || out.Auth.ClientToken == "" {
		return "", 0, errors.New("openbao login: the answer holds no token")
	}
	return out.Auth.ClientToken, time.Duration(out.Auth.LeaseDuration) * time.Second, nil
}
