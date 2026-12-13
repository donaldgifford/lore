package ingest

import (
	"bytes"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/google/go-github/v62/github"

	"github.com/donaldgifford/lore/internal/config"
)

// GitHub's webhook headers.
const (
	HeaderEvent     = "X-GitHub-Event"
	HeaderDelivery  = "X-GitHub-Delivery"
	HeaderTargetID  = "X-GitHub-Hook-Installation-Target-ID"
	HeaderSignature = "X-Hub-Signature-256"
)

// Rejections.
var (
	// ErrUnknownApp is a delivery for no app block (400).
	ErrUnknownApp = errors.New("ingest: delivery for no configured app")
	// ErrSignature is a missing, malformed or wrong signature (401).
	ErrSignature = errors.New("ingest: bad signature")
)

// Secrets holds each app block's webhook secret, read once at start.
type Secrets map[string]config.Secret

// ReadSecrets reads the webhook secret of every app block.
func ReadSecrets(cfg *config.Config) (Secrets, error) {
	out := make(Secrets, len(cfg.Apps))
	for _, app := range cfg.Apps {
		secret, err := app.WebhookSecret()
		if err != nil {
			return nil, err
		}
		out[app.Name] = secret
	}
	return out, nil
}

// appFor picks the app block a delivery is for by its
// X-GitHub-Hook-Installation-Target-ID, the App's id.
func appFor(cfg *config.Config, targetID string) (*config.App, error) {
	id, err := strconv.ParseInt(targetID, 10, 64)
	if err != nil {
		return nil, fmt.Errorf("%w: target id %q", ErrUnknownApp, targetID)
	}
	for _, app := range cfg.Apps {
		if app.AppID == id {
			return app, nil
		}
	}
	return nil, fmt.Errorf("%w: app id %d", ErrUnknownApp, id)
}

// verify checks body against X-Hub-Signature-256 under secret and
// returns the JSON payload (the payload field of a form-encoded body).
// Only the SHA-256 signature is accepted: go-github would fall back to
// SHA-1, so a delivery without a sha256= signature is rejected before it
// is asked. The compare is constant-time (hmac.Equal, in go-github).
func verify(secret config.Secret, signature, contentType string, body []byte) ([]byte, error) {
	if !strings.HasPrefix(signature, "sha256=") {
		return nil, fmt.Errorf("%w: no sha256 signature", ErrSignature)
	}
	payload, err := github.ValidatePayloadFromBody(contentType, bytes.NewReader(body), signature, secret.Bytes())
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrSignature, err)
	}
	return payload, nil
}
