// Package seal encrypts what lore stores and a copy of the database must
// not give away: people's GitHub tokens (ADR-0003).
//
// A Sealer turns a secret into bytes for a bytea column and back. Transit
// is the one every deployment uses: OpenBao's transit engine holds the
// key and does the encryption, so the key is never in lore's memory or
// its configuration. Local seals with a key from a file, for local
// development only, where the key would otherwise sit beside the
// database's own credentials.
//
// Both bind a sealed value to its context, the row it belongs to, so a
// ciphertext copied into another person's row does not open there.
//
// Transit gets its OpenBao token from a TokenSource. TokenFunc reads a
// file kept current by something else; KubernetesLogin logs in to
// OpenBao's Kubernetes auth method as the pod's ServiceAccount, so no
// OpenBao token is kept in the cluster. A request OpenBao refuses with
// 403 renews the token and is sent once more.
package seal

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
)

// ErrOpen is returned when a sealed value cannot be opened: it was not
// sealed by this key, was sealed for another context, or was altered.
var ErrOpen = errors.New("sealed value cannot be opened")

// Sealer encrypts and decrypts small secrets.
type Sealer interface {
	// Seal encrypts plaintext, bound to context: Open gives it back only
	// for the same context.
	Seal(ctx context.Context, plaintext, context []byte) ([]byte, error)
	// Open decrypts what Seal returned. It reports ErrOpen for a value
	// that is not this key's, or not this context's.
	Open(ctx context.Context, sealed, context []byte) ([]byte, error)
}

// LocalKeySize is the size of a Local key, in bytes.
const LocalKeySize = 32

// localPrefix marks a value Local sealed, and with which format.
const localPrefix = "l1:"

// Local seals with AES-256-GCM under a key held in memory.
type Local struct {
	aead cipher.AEAD
}

var _ Sealer = (*Local)(nil)

// NewLocal returns a Local on key, which is LocalKeySize bytes, or that
// many in standard base64 as `openssl rand -base64 32` writes them.
func NewLocal(key []byte) (*Local, error) {
	if len(key) != LocalKeySize {
		decoded, err := base64.StdEncoding.DecodeString(string(key))
		if err != nil || len(decoded) != LocalKeySize {
			return nil, fmt.Errorf("token key must be %d bytes, raw or in base64", LocalKeySize)
		}
		key = decoded
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("token key: %w", err)
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("token key: %w", err)
	}
	return &Local{aead: aead}, nil
}

// Seal implements Sealer.
func (l *Local) Seal(_ context.Context, plaintext, aad []byte) ([]byte, error) {
	out := make([]byte, len(localPrefix)+l.aead.NonceSize(), len(localPrefix)+l.aead.NonceSize()+len(plaintext)+l.aead.Overhead())
	copy(out, localPrefix)
	nonce := out[len(localPrefix):]
	// crypto/rand.Read never fails.
	_, _ = rand.Read(nonce)
	return l.aead.Seal(out, nonce, plaintext, aad), nil
}

// Open implements Sealer.
func (l *Local) Open(_ context.Context, sealed, aad []byte) ([]byte, error) {
	n := len(localPrefix) + l.aead.NonceSize()
	if len(sealed) < n || string(sealed[:len(localPrefix)]) != localPrefix {
		return nil, ErrOpen
	}
	plaintext, err := l.aead.Open(nil, sealed[len(localPrefix):n], sealed[n:], aad)
	if err != nil {
		return nil, ErrOpen
	}
	return plaintext, nil
}
