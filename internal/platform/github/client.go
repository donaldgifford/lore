package github

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	gogithub "github.com/google/go-github/v62/github"
	"golang.org/x/time/rate"
)

// Rate-limit resources ReadRateLimit reports.
const (
	ResourceCore    = "core"
	ResourceGraphQL = "graphql"
)

// Client authenticates with one bearer token: an installation token or a
// person's user access token. It is the transport the read and act
// clients share, and is safe for concurrent use.
type Client struct {
	gh         *gogithub.Client
	httpClient *http.Client
	baseURL    string
	limiter    *rate.Limiter
}

// ClientOption tunes the constructed Client.
type ClientOption func(*Client)

// WithHTTPClient injects the base HTTP client, whose transport the token
// transport wraps. Used in tests.
func WithHTTPClient(httpClient *http.Client) ClientOption {
	return func(c *Client) { c.httpClient = httpClient }
}

// WithRateLimit overrides the client-side limiter.
func WithRateLimit(r rate.Limit, burst int) ClientOption {
	return func(c *Client) { c.limiter = rate.NewLimiter(r, burst) }
}

// NewClient builds a Client that sends token as a bearer token. endpoint
// is the API base URL, and empty means api.github.com.
func NewClient(token, endpoint string, opts ...ClientOption) (*Client, error) {
	if token == "" {
		return nil, errors.New("github: token required")
	}
	c := &Client{
		baseURL: endpoint,
		limiter: rate.NewLimiter(defaultRateLimit, defaultRateBurst),
	}
	for _, opt := range opts {
		opt(c)
	}
	base := defaultTransport
	if c.httpClient != nil && c.httpClient.Transport != nil {
		base = c.httpClient.Transport
	}
	gh, err := buildGoGitHubClient(&http.Client{Transport: &tokenTransport{token: token, base: base}}, c.baseURL)
	if err != nil {
		return nil, err
	}
	c.gh = gh
	return c, nil
}

// Response is what a REST call reports beside its decoded body.
type Response struct {
	StatusCode int
	Header     http.Header
	// NextPage is the next page number, and 0 after the last page.
	NextPage int
}

// Do sends one REST request and decodes the JSON answer into out, which
// may be nil. path is relative to the API base, such as
// "repos/o/r/pulls/1". body, when not nil, is sent as JSON. accept, when
// not empty, replaces the Accept header, and when out is an io.Writer the
// raw body is copied to it (the diff media type). Errors are classified.
func (c *Client) Do(ctx context.Context, method, path string, body, out any, accept string) (*Response, error) {
	if err := c.limiter.Wait(ctx); err != nil {
		return nil, err
	}
	req, err := c.gh.NewRequest(method, strings.TrimPrefix(path, "/"), body)
	if err != nil {
		return nil, fmt.Errorf("github: %s %s: %w", method, path, err)
	}
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	resp, err := c.gh.Do(ctx, req, out)
	if err != nil {
		return toResponse(resp), fmt.Errorf("github: %s %s: %w", method, path, classifyErr(resp, err))
	}
	return toResponse(resp), nil
}

func toResponse(resp *gogithub.Response) *Response {
	if resp == nil || resp.Response == nil {
		return nil
	}
	return &Response{StatusCode: resp.StatusCode, Header: resp.Header, NextPage: resp.NextPage}
}

// GraphQLError is one entry of a GraphQL response's errors array.
type GraphQLError struct {
	Type    string `json:"type"`
	Message string `json:"message"`
	Path    []any  `json:"path"`
}

// GraphQLErrors is returned when a GraphQL response carries errors. A
// response can carry both data and errors, and out is filled either way.
type GraphQLErrors []GraphQLError

// Error implements error.
func (e GraphQLErrors) Error() string {
	msgs := make([]string, 0, len(e))
	for _, ge := range e {
		msgs = append(msgs, ge.Message)
	}
	return "github: graphql: " + strings.Join(msgs, "; ")
}

// NotFound reports whether every error is a NOT_FOUND: the node does not
// exist, or the token cannot see it.
func (e GraphQLErrors) NotFound() bool {
	for _, ge := range e {
		if ge.Type != "NOT_FOUND" {
			return false
		}
	}
	return len(e) > 0
}

// RateLimited reports whether any error is a RATE_LIMITED.
func (e GraphQLErrors) RateLimited() bool {
	for _, ge := range e {
		if ge.Type == "RATE_LIMITED" {
			return true
		}
	}
	return false
}

// GraphQL posts one query to the GraphQL endpoint and decodes the data
// object into out. Transport and HTTP errors are classified. Errors in
// the response body are returned as GraphQLErrors, wrapped in ErrNotFound
// when they are all NOT_FOUND and in a RateLimitedError when any is
// RATE_LIMITED.
func (c *Client) GraphQL(ctx context.Context, query string, vars map[string]any, out any) error {
	if err := c.limiter.Wait(ctx); err != nil {
		return err
	}
	// go-github resolves "graphql" against api.github.com/ and, for an
	// enterprise base of .../api/v3/, the sibling .../api/graphql.
	path := "graphql"
	if c.baseURL != "" && !isPublicGitHub(c.baseURL) {
		path = "../graphql"
	}
	req, err := c.gh.NewRequest(http.MethodPost, path, map[string]any{"query": query, "variables": vars})
	if err != nil {
		return fmt.Errorf("github: graphql: %w", err)
	}
	var raw bytes.Buffer
	resp, err := c.gh.Do(ctx, req, io.Writer(&raw))
	if err != nil {
		return fmt.Errorf("github: graphql: %w", classifyErr(resp, err))
	}
	var envelope struct {
		Data   json.RawMessage `json:"data"`
		Errors GraphQLErrors   `json:"errors"`
	}
	if err := json.Unmarshal(raw.Bytes(), &envelope); err != nil {
		return fmt.Errorf("github: graphql: decode response: %w: %w", ErrTransient, err)
	}
	if out != nil && len(envelope.Data) > 0 && !bytes.Equal(envelope.Data, []byte("null")) {
		if err := json.Unmarshal(envelope.Data, out); err != nil {
			return fmt.Errorf("github: graphql: decode data: %w: %w", ErrPermanent, err)
		}
	}
	switch {
	case len(envelope.Errors) == 0:
		return nil
	case envelope.Errors.RateLimited():
		return &RateLimitedError{RetryAfter: retryAfter(resp.Header), Cause: envelope.Errors}
	case envelope.Errors.NotFound():
		return fmt.Errorf("%w: %w", ErrNotFound, envelope.Errors)
	}
	return fmt.Errorf("%w: %w", ErrPermanent, envelope.Errors)
}

// Reading is one resource's rate limit as GitHub reports it.
type Reading struct {
	Limit     int
	Remaining int
	Reset     time.Time
}

// Readings is the answer of GET /rate_limit.
type Readings struct {
	// Resources is keyed by ResourceCore and ResourceGraphQL.
	Resources map[string]Reading
	// ObservedAt is the response's Date header: GitHub's clock, not ours.
	ObservedAt time.Time
}

// ReadRateLimit reads GET /rate_limit and returns the resources the
// budget tracks. The endpoint does not count against the limit, so the
// call skips the client-side limiter.
func (c *Client) ReadRateLimit(ctx context.Context) (*Readings, error) {
	limits, resp, err := c.gh.RateLimit.Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("github: read rate limit: %w", classifyErr(resp, err))
	}
	if limits.GetCore() == nil || limits.GetGraphQL() == nil {
		return nil, errors.New("github: /rate_limit lacks resources.core or resources.graphql")
	}
	return &Readings{
		Resources: map[string]Reading{
			ResourceCore:    toReading(limits.GetCore()),
			ResourceGraphQL: toReading(limits.GetGraphQL()),
		},
		ObservedAt: observedAt(resp),
	}, nil
}

func toReading(r *gogithub.Rate) Reading {
	return Reading{Limit: r.Limit, Remaining: r.Remaining, Reset: r.Reset.UTC()}
}

// observedAt is the response's Date header, falling back to the local
// clock only when the header is absent or malformed.
func observedAt(resp *gogithub.Response) time.Time {
	if resp != nil && resp.Response != nil {
		if t, err := http.ParseTime(resp.Header.Get("Date")); err == nil {
			return t.UTC()
		}
	}
	return time.Now().UTC()
}
