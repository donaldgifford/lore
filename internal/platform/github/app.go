package github

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
	"time"

	ghinstallation "github.com/bradleyfalzon/ghinstallation/v2"
	gogithub "github.com/google/go-github/v62/github"
	"golang.org/x/time/rate"
)

// installationsPageSize is the page size for GET /app/installations.
const installationsPageSize = 100

// Installation is one installation of the App on an account.
type Installation struct {
	ID int64
	// Account is the login the App is installed on, and AccountID and
	// AccountType ("User" or "Organization") describe it.
	Account     string
	AccountID   int64
	AccountType string
	// SuspendedAt is zero unless the installation is suspended.
	SuspendedAt time.Time
	// RepositorySelection is "all" or "selected".
	RepositorySelection string
}

// AppClient authenticates as the GitHub App itself (a signed JWT), not as
// one installation. It lists installations, mints and revokes
// installation tokens, and reads and redelivers the App's webhook
// deliveries. It is safe for concurrent use.
type AppClient struct {
	gh         *gogithub.Client
	httpClient *http.Client
	baseURL    string
	limiter    *rate.Limiter

	// transport is the base transport, without the JWT, that Revoke wraps
	// with the token being revoked.
	transport http.RoundTripper
}

// AppOption tunes the constructed AppClient.
type AppOption func(*AppClient)

// WithAppHTTPClient injects the base HTTP client. Its transport carries
// the App JWT transport. Used in tests.
func WithAppHTTPClient(httpClient *http.Client) AppOption {
	return func(c *AppClient) { c.httpClient = httpClient }
}

// WithAppRateLimit overrides the client-side limiter.
func WithAppRateLimit(r rate.Limit, burst int) AppOption {
	return func(c *AppClient) { c.limiter = rate.NewLimiter(r, burst) }
}

// NewAppClient builds an AppClient from the App id and its PEM private
// key. endpoint is the API base URL, and empty means api.github.com.
func NewAppClient(appID int64, key []byte, endpoint string, opts ...AppOption) (*AppClient, error) {
	if appID == 0 {
		return nil, errors.New("github: app id required")
	}
	if len(key) == 0 {
		return nil, errors.New("github: app private key required")
	}

	c := &AppClient{
		baseURL: endpoint,
		limiter: rate.NewLimiter(defaultRateLimit, defaultRateBurst),
	}
	for _, opt := range opts {
		opt(c)
	}

	transport := defaultTransport
	if c.httpClient != nil && c.httpClient.Transport != nil {
		transport = c.httpClient.Transport
	}
	atr, err := ghinstallation.NewAppsTransport(transport, appID, key)
	if err != nil {
		return nil, fmt.Errorf("github: app transport: %w", err)
	}
	if c.baseURL != "" && !isPublicGitHub(c.baseURL) {
		atr.BaseURL = c.baseURL
	}

	gh, err := buildGoGitHubClient(&http.Client{Transport: atr}, c.baseURL)
	if err != nil {
		return nil, err
	}
	c.gh = gh
	c.transport = transport
	return c, nil
}

// Mint creates an installation token with
// POST /app/installations/{id}/access_tokens, restricted to perms and,
// when repoIDs is not empty, to those repositories. perms is required: a
// token with every permission the App holds is never what lore wants,
// since the App holds write permissions only so that people's own tokens
// can use them (ADR-0005). GitHub answers a permission the App lacks with
// 422, returned as ErrTokenPermissions with the requested set.
func (c *AppClient) Mint(
	ctx context.Context, installationID int64, perms map[string]string, repoIDs []int64,
) (string, time.Time, error) {
	if installationID == 0 {
		return "", time.Time{}, errors.New("github: installation id required")
	}
	if len(perms) == 0 {
		return "", time.Time{}, errors.New("github: mint needs the permissions to request")
	}
	if err := c.limiter.Wait(ctx); err != nil {
		return "", time.Time{}, err
	}
	// The request is built by hand: go-github's InstallationPermissions
	// struct would drop a permission name it does not know, hiding a
	// typo.
	path := fmt.Sprintf("app/installations/%d/access_tokens", installationID)
	req, err := c.gh.NewRequest(http.MethodPost, path, &mintRequest{RepositoryIDs: repoIDs, Permissions: perms})
	if err != nil {
		return "", time.Time{}, fmt.Errorf("github: mint installation token: %w", err)
	}
	tok := new(gogithub.InstallationToken)
	resp, err := c.gh.Do(ctx, req, tok)
	if err != nil {
		switch {
		case resp != nil && resp.StatusCode == http.StatusUnprocessableEntity:
			return "", time.Time{}, fmt.Errorf("github: mint installation token with permissions %s: %w: %w",
				formatPerms(perms), ErrTokenPermissions, err)
		case resp != nil && resp.StatusCode == http.StatusNotFound:
			return "", time.Time{}, fmt.Errorf("github: mint installation token: %w: %w", ErrInstallationGone, err)
		}
		return "", time.Time{}, fmt.Errorf("github: mint installation token: %w", classifyErr(resp, err))
	}
	if tok.GetToken() == "" {
		return "", time.Time{}, errors.New("github: mint returned an empty token")
	}
	return tok.GetToken(), tok.GetExpiresAt().Time, nil
}

// mintRequest is the access-token request body.
type mintRequest struct {
	RepositoryIDs []int64           `json:"repository_ids,omitempty"`
	Permissions   map[string]string `json:"permissions"`
}

// formatPerms renders a permission set sorted, for errors.
func formatPerms(perms map[string]string) string {
	parts := make([]string, 0, len(perms))
	for _, k := range slices.Sorted(maps.Keys(perms)) {
		parts = append(parts, k+":"+perms[k])
	}
	return strings.Join(parts, ",")
}

// Revoke ends token with DELETE /installation/token, authenticated as the
// token itself.
func (c *AppClient) Revoke(ctx context.Context, token string) error {
	if token == "" {
		return errors.New("github: revoke needs a token")
	}
	gh, err := buildGoGitHubClient(&http.Client{Transport: &tokenTransport{token: token, base: c.transport}}, c.baseURL)
	if err != nil {
		return err
	}
	if err := c.limiter.Wait(ctx); err != nil {
		return err
	}
	resp, err := gh.Apps.RevokeInstallationToken(ctx)
	if err != nil {
		return fmt.Errorf("github: revoke installation token: %w", classifyErr(resp, err))
	}
	return nil
}

// ListInstallations pages GET /app/installations and returns every
// installation of the App. Dropping suspended installations and the ones
// with no scope block is the caller's job.
func (c *AppClient) ListInstallations(ctx context.Context) ([]Installation, error) {
	opt := &gogithub.ListOptions{PerPage: installationsPageSize}
	var all []Installation
	for {
		if err := c.limiter.Wait(ctx); err != nil {
			return nil, err
		}
		page, resp, err := c.gh.Apps.ListInstallations(ctx, opt)
		if err != nil {
			return nil, fmt.Errorf("github: list installations: %w", classifyErr(resp, err))
		}
		for _, in := range page {
			all = append(all, toInstallation(in))
		}
		if resp.NextPage == 0 {
			return all, nil
		}
		opt.Page = resp.NextPage
	}
}

func toInstallation(in *gogithub.Installation) Installation {
	return Installation{
		ID:                  in.GetID(),
		Account:             in.GetAccount().GetLogin(),
		AccountID:           in.GetAccount().GetID(),
		AccountType:         in.GetAccount().GetType(),
		SuspendedAt:         in.GetSuspendedAt().Time,
		RepositorySelection: in.GetRepositorySelection(),
	}
}

// HookDelivery is one attempt to deliver the App's webhook, as
// GET /app/hook/deliveries lists it.
type HookDelivery struct {
	// ID is GitHub's id for this attempt. Later attempts have higher ids.
	ID int64
	// GUID is X-GitHub-Delivery, shared by redeliveries of one event.
	GUID        string
	DeliveredAt time.Time
	Redelivery  bool
	// StatusCode is the receiver's answer, and 0 when GitHub got none.
	StatusCode     int
	Status         string
	Event, Action  string
	InstallationID int64
	RepositoryID   int64
}

// OK reports whether the receiver answered 2xx.
func (d *HookDelivery) OK() bool { return d.StatusCode >= 200 && d.StatusCode < 300 }

// ListHookDeliveries reads one page of GET /app/hook/deliveries with the
// App JWT, newest first: perPage deliveries from cursor ("" for the
// newest). next is the cursor of the following page, "" after the last.
// App-JWT calls spend no installation's budget.
func (c *AppClient) ListHookDeliveries(
	ctx context.Context, cursor string, perPage int,
) (out []HookDelivery, next string, err error) {
	if err := c.limiter.Wait(ctx); err != nil {
		return nil, "", err
	}
	opt := &gogithub.ListCursorOptions{Cursor: cursor, PerPage: perPage}
	page, resp, err := c.gh.Apps.ListHookDeliveries(ctx, opt)
	if err != nil {
		return nil, "", fmt.Errorf("github: list hook deliveries: %w", classifyErr(resp, err))
	}
	out = make([]HookDelivery, 0, len(page))
	for _, d := range page {
		out = append(out, HookDelivery{
			ID: d.GetID(), GUID: d.GetGUID(), DeliveredAt: d.GetDeliveredAt().Time, Redelivery: d.GetRedelivery(),
			StatusCode: d.GetStatusCode(), Status: d.GetStatus(), Event: d.GetEvent(), Action: d.GetAction(),
			InstallationID: d.GetInstallationID(), RepositoryID: d.GetRepositoryID(),
		})
	}
	return out, resp.Cursor, nil
}

// RedeliverHook asks GitHub to deliver attempt id again with
// POST /app/hook/deliveries/{id}/attempts.
func (c *AppClient) RedeliverHook(ctx context.Context, id int64) error {
	if err := c.limiter.Wait(ctx); err != nil {
		return err
	}
	_, resp, err := c.gh.Apps.RedeliverHookDelivery(ctx, id)
	// GitHub answers 202 with an empty object, which go-github reports as
	// an AcceptedError.
	var accepted *gogithub.AcceptedError
	if err != nil && !errors.As(err, &accepted) {
		return fmt.Errorf("github: redeliver hook delivery %d: %w", id, classifyErr(resp, err))
	}
	return nil
}
