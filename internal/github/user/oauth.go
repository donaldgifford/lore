// Package user is lore's GitHub client for one signed-in person
// (ADR-0003).
//
// OAuth is the token half of the App's user authorisation flow: a code
// from the browser becomes a pair of tokens, and a refresh token becomes
// the next pair. Client reads GitHub with a person's access token: who
// they are, and which repositories GitHub lists for them, which is what
// lore lets them see (ADR-0004).
//
// A user token is the intersection of what the App may do and what the
// person may do, so nothing here can exceed either.
package user

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/donaldgifford/lore/internal/observability"
	"github.com/donaldgifford/lore/internal/platform/github"
)

// publicAPI and publicWeb are github.com's API and web addresses.
const (
	publicAPI = "api.github.com"
	publicWeb = "https://github.com"
)

// maxTokenBody bounds the token endpoint's answer.
const maxTokenBody = 1 << 16

// oauthTimeout bounds one call to the token endpoint.
const oauthTimeout = 15 * time.Second

// ErrGrantRefused is returned when GitHub will not exchange a code or a
// refresh token: it was used already, has expired, was revoked, or never
// was one. The person has to authorise again.
var ErrGrantRefused = errors.New("github refused the grant")

// GrantError is GitHub's refusal of a grant, with the code it gave.
type GrantError struct {
	// Code is GitHub's error code, such as bad_verification_code or
	// bad_refresh_token.
	Code        string
	Description string
}

func (e *GrantError) Error() string {
	return fmt.Sprintf("github refused the grant: %s: %s", e.Code, e.Description)
}

// Unwrap makes every refusal that is the grant's own fault an
// ErrGrantRefused. A refusal of the client's credentials is lore's
// misconfiguration and is not.
func (e *GrantError) Unwrap() error {
	switch e.Code {
	case "bad_verification_code", "bad_refresh_token", "redirect_uri_mismatch", "unverified_user_email":
		return ErrGrantRefused
	}
	return nil
}

// Tokens is a pair of user tokens. It prints and logs as "[redacted]".
type Tokens struct {
	Access           string
	Refresh          string
	AccessExpiresAt  time.Time
	RefreshExpiresAt time.Time
}

const redacted = "[redacted]"

// String implements fmt.Stringer.
func (Tokens) String() string { return redacted }

// GoString implements fmt.GoStringer.
func (Tokens) GoString() string { return redacted }

// LogValue implements slog.LogValuer.
func (Tokens) LogValue() slog.Value { return slog.StringValue(redacted) }

// OAuth exchanges codes and refresh tokens for the App's client.
type OAuth struct {
	clientID     string
	clientSecret string
	web          string
	http         *http.Client
	now          func() time.Time
}

// Option tunes an OAuth.
type Option func(*OAuth)

// WithHTTPClient replaces the HTTP client, in tests.
func WithHTTPClient(c *http.Client) Option { return func(o *OAuth) { o.http = c } }

// WithClock replaces the clock expiry times are counted from, in tests.
func WithClock(now func() time.Time) Option { return func(o *OAuth) { o.now = now } }

// WebBase is the address of GitHub's web pages for an API endpoint:
// github.com for api.github.com, and the same host for anything else.
func WebBase(endpoint string) (string, error) {
	u, err := url.Parse(endpoint)
	if err != nil || u.Host == "" {
		return "", fmt.Errorf("github endpoint %q is not a URL", endpoint)
	}
	if u.Host == publicAPI {
		return publicWeb, nil
	}
	return u.Scheme + "://" + u.Host, nil
}

// NewOAuth returns an OAuth for the App with this client id and secret.
// endpoint is the REST API base URL.
func NewOAuth(clientID, clientSecret, endpoint string, opts ...Option) (*OAuth, error) {
	if clientID == "" || clientSecret == "" {
		return nil, errors.New("sign-in needs the App's client_id and client secret")
	}
	web, err := WebBase(endpoint)
	if err != nil {
		return nil, err
	}
	o := &OAuth{
		clientID: clientID, clientSecret: clientSecret, web: web,
		http: &http.Client{
			Timeout:   oauthTimeout,
			Transport: observability.ClientTransport(nil, "github", github.Route, false),
		}, now: time.Now,
	}
	for _, opt := range opts {
		opt(o)
	}
	return o, nil
}

// ClientID is the App's client id, which the browser's half of the flow
// needs.
func (o *OAuth) ClientID() string { return o.clientID }

// AuthorizeURL is where the browser is sent to authorise the App.
func (o *OAuth) AuthorizeURL() string { return o.web + "/login/oauth/authorize" }

// Exchange turns the code the browser came back with into tokens.
// verifier is the PKCE verifier whose challenge went out with the
// authorise request, and redirectURI the one that request named.
func (o *OAuth) Exchange(ctx context.Context, code, verifier, redirectURI string) (*Tokens, error) {
	form := url.Values{"code": {code}, "code_verifier": {verifier}}
	if redirectURI != "" {
		form.Set("redirect_uri", redirectURI)
	}
	return o.grant(ctx, form)
}

// Refresh turns a refresh token into the next pair. The refresh token is
// good once: after this call it is spent, whether or not the caller
// keeps the answer.
func (o *OAuth) Refresh(ctx context.Context, refreshToken string) (*Tokens, error) {
	return o.grant(ctx, url.Values{"grant_type": {"refresh_token"}, "refresh_token": {refreshToken}})
}

type tokenAnswer struct {
	AccessToken      string `json:"access_token"`
	ExpiresIn        int64  `json:"expires_in"`
	RefreshToken     string `json:"refresh_token"`
	RefreshExpiresIn int64  `json:"refresh_token_expires_in"`
	Error            string `json:"error"`
	ErrorDescription string `json:"error_description"`
}

func (o *OAuth) grant(ctx context.Context, form url.Values) (*Tokens, error) {
	form.Set("client_id", o.clientID)
	form.Set("client_secret", o.clientSecret)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, o.web+"/login/oauth/access_token", strings.NewReader(form.Encode()))
	if err != nil {
		return nil, fmt.Errorf("token request: %w", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	asked := o.now()
	resp, err := o.http.Do(req)
	if err != nil {
		// A *url.Error names the URL, which holds no secret: the grant
		// travels in the body.
		return nil, fmt.Errorf("token request: %w", err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxTokenBody))
	if err != nil {
		return nil, fmt.Errorf("token request: read answer: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("token request: status %d", resp.StatusCode)
	}
	var ans tokenAnswer
	if err := json.Unmarshal(raw, &ans); err != nil {
		// The body is not quoted: it could hold a token.
		return nil, errors.New("token request: the answer is not JSON")
	}
	// GitHub reports a refused grant in a 200.
	if ans.Error != "" {
		return nil, &GrantError{Code: ans.Error, Description: ans.ErrorDescription}
	}
	if ans.AccessToken == "" || ans.RefreshToken == "" || ans.ExpiresIn <= 0 || ans.RefreshExpiresIn <= 0 {
		return nil, errors.New("token request: the answer holds no expiring token pair: " +
			"the App must have \"Expire user authorization tokens\" turned on")
	}
	return &Tokens{
		Access:           ans.AccessToken,
		Refresh:          ans.RefreshToken,
		AccessExpiresAt:  asked.Add(time.Duration(ans.ExpiresIn) * time.Second),
		RefreshExpiresAt: asked.Add(time.Duration(ans.RefreshExpiresIn) * time.Second),
	}, nil
}
