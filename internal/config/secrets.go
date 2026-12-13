package config

import (
	"bytes"
	"errors"
	"fmt"
	"log/slog"
	"os"
)

const redacted = "[redacted]"

// ErrNotConfigured is returned when the file names no path for a secret a
// role needs.
var ErrNotConfigured = errors.New("not configured")

// Secret holds a value read from a mounted secret file. It prints, logs
// and marshals as "[redacted]", so it cannot leak through a log line, a
// %v or a Temporal payload by accident. Bytes and Reveal are the only way
// to the value.
type Secret struct {
	value []byte
}

// NewSecret wraps a copy of b, for callers that hold the value already.
func NewSecret(b []byte) Secret { return Secret{value: bytes.Clone(b)} }

// Bytes returns a copy of the value.
func (s Secret) Bytes() []byte { return bytes.Clone(s.value) }

// Reveal returns the value as a string.
func (s Secret) Reveal() string { return string(s.value) }

// IsZero reports whether no value was read.
func (s Secret) IsZero() bool { return len(s.value) == 0 }

// String implements fmt.Stringer.
func (Secret) String() string { return redacted }

// GoString implements fmt.GoStringer.
func (Secret) GoString() string { return redacted }

// LogValue implements slog.LogValuer.
func (Secret) LogValue() slog.Value { return slog.StringValue(redacted) }

// MarshalJSON implements json.Marshaler.
func (Secret) MarshalJSON() ([]byte, error) { return []byte(`"` + redacted + `"`), nil }

// ReadSecret reads the secret file at path, trimmed of surrounding
// whitespace. what names the attribute in errors, such as
// "store.writer_dsn_file". An unset path is ErrNotConfigured, and a
// missing or empty file is an error naming its path.
func ReadSecret(path, what string) (Secret, error) {
	if path == "" {
		return Secret{}, fmt.Errorf("%s: %w", what, ErrNotConfigured)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return Secret{}, fmt.Errorf("%s: %w", what, err)
	}
	b = bytes.TrimSpace(b)
	if len(b) == 0 {
		return Secret{}, fmt.Errorf("%s: %s is empty", what, path)
	}
	return Secret{value: b}, nil
}

// MigratorDSN reads the DSN migrations run with.
func (s *Store) MigratorDSN() (Secret, error) {
	return ReadSecret(s.MigratorDSNFile, "store.migrator_dsn_file")
}

// WriterDSN reads the DSN the ingest and worker roles connect with.
func (s *Store) WriterDSN() (Secret, error) {
	return ReadSecret(s.WriterDSNFile, "store.writer_dsn_file")
}

// APIDSN reads the DSN the api role connects with.
func (s *Store) APIDSN() (Secret, error) {
	return ReadSecret(s.APIDSNFile, "store.api_dsn_file")
}

// Key reads the key that seals tokens in local development.
func (t *Tokens) Key() (Secret, error) {
	return ReadSecret(t.KeyFile, "tokens.key_file")
}

// Token reads the OpenBao token.
func (t *Transit) Token() (Secret, error) {
	return ReadSecret(t.TokenFile, "tokens.transit.token_file")
}

// PrivateKey reads the App's private key.
func (a *App) PrivateKey() (Secret, error) {
	return ReadSecret(a.PrivateKeyFile, "app "+a.Name+" private_key_file")
}

// ClientSecret reads the App's OAuth client secret.
func (a *App) ClientSecret() (Secret, error) {
	return ReadSecret(a.ClientSecretFile, "app "+a.Name+" client_secret_file")
}

// WebhookSecret reads the App's webhook signing secret.
func (a *App) WebhookSecret() (Secret, error) {
	return ReadSecret(a.WebhookSecretFile, "app "+a.Name+" webhook_secret_file")
}
