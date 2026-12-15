package seal

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/donaldgifford/lore/internal/observability"
)

// transitTimeout bounds one call to OpenBao.
const transitTimeout = 10 * time.Second

// maxTransitBody bounds an answer from OpenBao. A token's ciphertext is
// a few hundred bytes.
const maxTransitBody = 1 << 20

// tokenHeader carries the OpenBao token.
const tokenHeader = "X-Vault-Token" //nolint:gosec // G101: a header name, not a credential

// TransitOptions are where OpenBao's transit engine is and which key
// seals.
type TransitOptions struct {
	// Address is OpenBao's base URL.
	Address string
	// Mount is the transit engine's mount path, and Key the key's name.
	Mount string
	Key   string
	// Token gives the OpenBao token. It is asked for every request, so
	// a token renewed in place is picked up.
	Token TokenSource
	// CAFile, when set, is the PEM bundle OpenBao's certificate is
	// checked against.
	CAFile string
	// HTTPClient replaces the default client, in tests.
	HTTPClient *http.Client
}

// Transit seals with OpenBao's transit engine. The key never leaves
// OpenBao: lore sends the plaintext over TLS and stores the ciphertext it
// gets back.
type Transit struct {
	// base is the transit mount's URL, <address>/v1/<mount>, and key
	// the key's name: an operation is at <base>/<operation>/<key>.
	base  string
	key   string
	token TokenSource
	http  *http.Client
}

var _ Sealer = (*Transit)(nil)

// NewTransit returns a Transit. It does not call OpenBao: see Check.
func NewTransit(opts *TransitOptions) (*Transit, error) {
	client := opts.HTTPClient
	if client == nil {
		var err error
		if client, err = TransitClient(opts.CAFile); err != nil {
			return nil, err
		}
	}
	return newTransit(opts, client)
}

func newTransit(opts *TransitOptions, client *http.Client) (*Transit, error) {
	u, err := url.Parse(opts.Address)
	if err != nil || u.Host == "" {
		return nil, fmt.Errorf("transit address %q is not a URL", opts.Address)
	}
	if opts.Token == nil || opts.Key == "" || opts.Mount == "" {
		return nil, errors.New("transit needs a mount, a key and a token")
	}
	return &Transit{
		base:  strings.TrimRight(opts.Address, "/") + "/v1/" + strings.Trim(opts.Mount, "/"),
		key:   url.PathEscape(opts.Key),
		token: opts.Token,
		http:  client,
	}, nil
}

// TransitClient is the client NewTransit makes when it is given none:
// the default transport, trusting caFile when there is one. A
// KubernetesLogin is given the same one.
func TransitClient(caFile string) (*http.Client, error) {
	transport, ok := http.DefaultTransport.(*http.Transport)
	if !ok {
		return nil, errors.New("transit: the default transport was replaced")
	}
	transport = transport.Clone()
	if caFile != "" {
		pool, err := caPool(caFile)
		if err != nil {
			return nil, err
		}
		transport.TLSClientConfig = &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}
	}
	return &http.Client{
		Transport: observability.ClientTransport(transport, "openbao", transitRoute, true),
		Timeout:   transitTimeout,
	}, nil
}

// transitRoute is an OpenBao request's template, "/v1/{}/encrypt/{}" or
// "/v1/auth/{}/login": the operation, without the mount, key or role
// names.
func transitRoute(req *http.Request) string {
	segs := strings.Split(strings.Trim(req.URL.Path, "/"), "/")
	login := len(segs) > 1 && segs[1] == "auth"
	for i := range segs {
		keep := i == 0 || (login && (i == 1 || i == 3)) || (!login && i == 2)
		if !keep {
			segs[i] = "{}"
		}
	}
	return "/" + strings.Join(segs, "/")
}

func caPool(path string) (*x509.CertPool, error) {
	pem, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("transit ca_file: %w", err)
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(pem) {
		return nil, fmt.Errorf("transit ca_file: %s holds no certificate", path)
	}
	return pool, nil
}

type transitRequest struct {
	Plaintext  string `json:"plaintext,omitempty"`
	Ciphertext string `json:"ciphertext,omitempty"`
	// AssociatedData binds the ciphertext to the row it is for.
	AssociatedData string `json:"associated_data,omitempty"`
}

type transitResponse struct {
	Data struct {
		Plaintext  string `json:"plaintext"`
		Ciphertext string `json:"ciphertext"`
	} `json:"data"`
	Errors []string `json:"errors"`
}

// StatusError is OpenBao answering with something other than success.
type StatusError struct {
	Op     string
	Status int
	// Messages are OpenBao's own, which name the problem and never hold
	// a secret.
	Messages []string
}

func (e *StatusError) Error() string {
	return fmt.Sprintf("transit %s: status %d: %s", e.Op, e.Status, strings.Join(e.Messages, "; "))
}

// call sends one transit request. A 403 is a token OpenBao no longer
// takes, revoked or expired early: the token is renewed and the request
// sent once more. A second 403 is returned as it is.
func (t *Transit) call(ctx context.Context, op string, in *transitRequest) (*transitResponse, error) {
	out, err := t.send(ctx, op, in)
	var status *StatusError
	if !errors.As(err, &status) || status.Status != http.StatusForbidden {
		return out, err
	}
	if renewErr := t.token.Renew(ctx); renewErr != nil {
		return nil, fmt.Errorf("transit %s: renew the token after a 403: %w", op, renewErr)
	}
	return t.send(ctx, op, in)
}

func (t *Transit) send(ctx context.Context, op string, in *transitRequest) (*transitResponse, error) {
	token, err := t.token.Token(ctx)
	if err != nil {
		return nil, fmt.Errorf("transit %s: read token: %w", op, err)
	}
	body, err := json.Marshal(in)
	if err != nil {
		return nil, fmt.Errorf("transit %s: %w", op, err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, t.base+"/"+op+"/"+t.key, bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("transit %s: %w", op, err)
	}
	req.Header.Set(tokenHeader, token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := t.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("transit %s: %w", op, err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxTransitBody))
	if err != nil {
		return nil, fmt.Errorf("transit %s: read answer: %w", op, err)
	}
	var out transitResponse
	// An error answer is not always JSON; the status is what matters.
	decodeErr := json.Unmarshal(raw, &out)
	if resp.StatusCode != http.StatusOK {
		return nil, &StatusError{Op: op, Status: resp.StatusCode, Messages: out.Errors}
	}
	if decodeErr != nil {
		return nil, fmt.Errorf("transit %s: decode answer: %w", op, decodeErr)
	}
	return &out, nil
}

// Seal implements Sealer.
func (t *Transit) Seal(ctx context.Context, plaintext, aad []byte) ([]byte, error) {
	out, err := t.call(ctx, "encrypt", &transitRequest{
		Plaintext:      base64.StdEncoding.EncodeToString(plaintext),
		AssociatedData: base64.StdEncoding.EncodeToString(aad),
	})
	if err != nil {
		return nil, err
	}
	if out.Data.Ciphertext == "" {
		return nil, errors.New("transit encrypt: the answer holds no ciphertext")
	}
	return []byte(out.Data.Ciphertext), nil
}

// Open implements Sealer.
func (t *Transit) Open(ctx context.Context, sealed, aad []byte) ([]byte, error) {
	out, err := t.call(ctx, "decrypt", &transitRequest{
		Ciphertext:     string(sealed),
		AssociatedData: base64.StdEncoding.EncodeToString(aad),
	})
	var status *StatusError
	if errors.As(err, &status) && status.Status == http.StatusBadRequest {
		// OpenBao answers 400 for a ciphertext it cannot decrypt.
		return nil, fmt.Errorf("%w: %w", ErrOpen, err)
	}
	if err != nil {
		return nil, err
	}
	plaintext, err := base64.StdEncoding.DecodeString(out.Data.Plaintext)
	if err != nil {
		return nil, fmt.Errorf("transit decrypt: decode plaintext: %w", err)
	}
	return plaintext, nil
}

// Check seals and opens a constant, so a wrong address, token, mount,
// key or policy shows when the role starts and not at the first sign-in.
func (t *Transit) Check(ctx context.Context) error {
	return Check(ctx, t)
}

// Check seals and opens a constant with s.
func Check(ctx context.Context, s Sealer) error {
	probe, where := []byte("lore sealer check"), []byte("check")
	sealed, err := s.Seal(ctx, probe, where)
	if err != nil {
		return err
	}
	opened, err := s.Open(ctx, sealed, where)
	if err != nil {
		return err
	}
	if !bytes.Equal(opened, probe) {
		return errors.New("sealer check: the value opened is not the value sealed")
	}
	return nil
}
