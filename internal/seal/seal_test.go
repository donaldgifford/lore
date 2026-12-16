package seal

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func testKey() []byte { return bytes.Repeat([]byte{7}, LocalKeySize) }

func TestLocal(t *testing.T) {
	l, err := NewLocal(testKey())
	if err != nil {
		t.Fatalf("NewLocal() error = %v", err)
	}
	ctx := t.Context()
	secret, row := []byte("ghu_secret"), []byte("user:7:access")

	sealed, err := l.Seal(ctx, secret, row)
	if err != nil {
		t.Fatalf("Seal() error = %v", err)
	}
	if bytes.Contains(sealed, secret) {
		t.Fatal("Seal() left the plaintext in its output")
	}
	again, err := l.Seal(ctx, secret, row)
	if err != nil || bytes.Equal(sealed, again) {
		t.Errorf("Seal() twice = equal outputs (err %v), want a fresh nonce each time", err)
	}
	if got, err := l.Open(ctx, sealed, row); err != nil || !bytes.Equal(got, secret) {
		t.Errorf("Open() = %q, %v, want %q", got, err, secret)
	}

	tampered := bytes.Clone(sealed)
	tampered[len(tampered)-1] ^= 1
	other, err := NewLocal(bytes.Repeat([]byte{8}, LocalKeySize))
	if err != nil {
		t.Fatal(err)
	}
	refused := []struct {
		name   string
		sealer Sealer
		sealed []byte
		row    []byte
	}{
		{name: "another row", sealer: l, sealed: sealed, row: []byte("user:8:access")},
		{name: "altered", sealer: l, sealed: tampered, row: row},
		{name: "another key", sealer: other, sealed: sealed, row: row},
		{name: "too short", sealer: l, sealed: []byte("l1:"), row: row},
		{name: "not ours", sealer: l, sealed: []byte("vault:v1:AAAAAAAAAAAAAAAAAAAAAAAA"), row: row},
	}
	for _, tt := range refused {
		t.Run(tt.name, func(t *testing.T) {
			if got, err := tt.sealer.Open(ctx, tt.sealed, tt.row); !errors.Is(err, ErrOpen) {
				t.Errorf("Open() = %q, %v, want ErrOpen", got, err)
			}
		})
	}
}

func TestNewLocalKey(t *testing.T) {
	encoded := []byte(base64.StdEncoding.EncodeToString(testKey()))
	if _, err := NewLocal(encoded); err != nil {
		t.Errorf("NewLocal(base64 key) error = %v", err)
	}
	for _, bad := range [][]byte{nil, []byte("short"), []byte(base64.StdEncoding.EncodeToString([]byte("sixteen byte key")))} {
		if _, err := NewLocal(bad); err == nil {
			t.Errorf("NewLocal(%d bytes) = nil error, want one", len(bad))
		}
	}
}

// fakeTransit is the two transit operations over a Local, so a value
// sealed through it opens only with the same associated data.
func fakeTransit(t *testing.T, wantToken string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(transitMux(t, func(token string) bool { return token == wantToken }))
	t.Cleanup(srv.Close)
	return srv
}

// transitMux serves the transit operations to the tokens allow takes.
func transitMux(t *testing.T, allow func(token string) bool) *http.ServeMux {
	t.Helper()
	l, err := NewLocal(testKey())
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	handle := func(op string, fn func(in *transitRequest) (map[string]string, bool)) {
		mux.HandleFunc("POST /v1/transit/"+op+"/lore-tokens", func(w http.ResponseWriter, r *http.Request) {
			if !allow(r.Header.Get(tokenHeader)) {
				w.WriteHeader(http.StatusForbidden)
				_ = json.NewEncoder(w).Encode(map[string]any{"errors": []string{"permission denied"}})
				return
			}
			var in transitRequest
			if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			data, ok := fn(&in)
			if !ok {
				w.WriteHeader(http.StatusBadRequest)
				_ = json.NewEncoder(w).Encode(map[string]any{"errors": []string{"cipher: message authentication failed"}})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"data": data})
		})
	}
	b64 := base64.StdEncoding
	handle("encrypt", func(in *transitRequest) (map[string]string, bool) {
		plain, err1 := b64.DecodeString(in.Plaintext)
		aad, err2 := b64.DecodeString(in.AssociatedData)
		if err1 != nil || err2 != nil {
			return nil, false
		}
		sealed, _ := l.Seal(t.Context(), plain, aad)
		return map[string]string{"ciphertext": "vault:v1:" + b64.EncodeToString(sealed)}, true
	})
	handle("decrypt", func(in *transitRequest) (map[string]string, bool) {
		sealed, err1 := b64.DecodeString(strings.TrimPrefix(in.Ciphertext, "vault:v1:"))
		aad, err2 := b64.DecodeString(in.AssociatedData)
		if err1 != nil || err2 != nil {
			return nil, false
		}
		plain, err := l.Open(t.Context(), sealed, aad)
		if err != nil {
			return nil, false
		}
		return map[string]string{"plaintext": b64.EncodeToString(plain)}, true
	})
	return mux
}

func TestTransit(t *testing.T) {
	srv := fakeTransit(t, "s.token")
	token := "s.token"
	tr, err := NewTransit(&TransitOptions{
		Address: srv.URL + "/", Mount: "transit", Key: "lore-tokens",
		Token: TokenFunc(func() (string, error) { return token, nil }),
	})
	if err != nil {
		t.Fatalf("NewTransit() error = %v", err)
	}
	ctx := t.Context()
	if err := tr.Check(ctx); err != nil {
		t.Fatalf("Check() error = %v", err)
	}

	secret, row := []byte("ghr_secret"), []byte("user:7:refresh")
	sealed, err := tr.Seal(ctx, secret, row)
	if err != nil || !strings.HasPrefix(string(sealed), "vault:v1:") || bytes.Contains(sealed, secret) {
		t.Fatalf("Seal() = %q, %v, want OpenBao's ciphertext", sealed, err)
	}
	if got, err := tr.Open(ctx, sealed, row); err != nil || !bytes.Equal(got, secret) {
		t.Errorf("Open() = %q, %v, want %q", got, err, secret)
	}
	if _, err := tr.Open(ctx, sealed, []byte("user:8:refresh")); !errors.Is(err, ErrOpen) {
		t.Errorf("Open(another row) error = %v, want ErrOpen", err)
	}

	// A token that stopped working is an outage, not a bad ciphertext,
	// and the next token is picked up without a restart.
	token = "s.expired"
	var status *StatusError
	if _, err := tr.Open(ctx, sealed, row); !errors.As(err, &status) || status.Status != http.StatusForbidden || errors.Is(err, ErrOpen) {
		t.Errorf("Open(with a refused token) error = %v, want a 403 StatusError that is not ErrOpen", err)
	}
	token = "s.token"
	if _, err := tr.Open(ctx, sealed, row); err != nil {
		t.Errorf("Open() after the token was renewed: %v", err)
	}
}

func TestNewTransitRefuses(t *testing.T) {
	token := TokenFunc(func() (string, error) { return "t", nil })
	for name, opts := range map[string]*TransitOptions{
		"no address": {Mount: "transit", Key: "k", Token: token},
		"no key":     {Address: "https://bao:8200", Mount: "transit", Token: token},
		"no token":   {Address: "https://bao:8200", Mount: "transit", Key: "k"},
		"no ca file": {Address: "https://bao:8200", Mount: "transit", Key: "k", Token: token, CAFile: "/does/not/exist.pem"},
	} {
		if _, err := NewTransit(opts); err == nil {
			t.Errorf("NewTransit(%s) = nil error, want one", name)
		}
	}
}

// rotating is a TokenSource whose Renew moves to the next token.
type rotating struct {
	tokens  []string
	at      int
	renews  int
	failing bool
}

func (r *rotating) Token(context.Context) (string, error) { return r.tokens[r.at], nil }

func (r *rotating) Renew(context.Context) error {
	r.renews++
	if r.failing {
		return errors.New("openbao login: connection refused")
	}
	r.at = min(r.at+1, len(r.tokens)-1)
	return nil
}

func TestTransitRenewsOnceAfterA403(t *testing.T) {
	srv := fakeTransit(t, "s.token")
	tests := []struct {
		name    string
		src     *rotating
		renews  int
		wantErr bool
	}{
		{name: "a good token", src: &rotating{tokens: []string{"s.token"}}},
		{name: "a 403, then success", src: &rotating{tokens: []string{"s.revoked", "s.token"}}, renews: 1},
		{name: "two 403s", src: &rotating{tokens: []string{"s.revoked", "s.other", "s.token"}}, renews: 1, wantErr: true},
		{name: "renewing fails", src: &rotating{tokens: []string{"s.revoked"}, failing: true}, renews: 1, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tr, err := NewTransit(&TransitOptions{Address: srv.URL, Mount: "transit", Key: "lore-tokens", Token: tt.src})
			if err != nil {
				t.Fatal(err)
			}
			_, err = tr.Seal(t.Context(), []byte("ghu_secret"), []byte("user:7:access"))
			if (err != nil) != tt.wantErr || tt.src.renews != tt.renews {
				t.Errorf("Seal() = %v after %d renewals, want an error: %t after %d", err, tt.src.renews, tt.wantErr, tt.renews)
			}
			var status *StatusError
			if tt.name == "two 403s" && (!errors.As(err, &status) || status.Status != http.StatusForbidden) {
				t.Errorf("Seal() error = %v, want the second 403 as it is", err)
			}
		})
	}
}
