package github

import (
	"fmt"
	"net/http"
	"strings"

	gogithub "github.com/google/go-github/v62/github"
	"golang.org/x/time/rate"
)

// Default client-side pace: 4500 requests an hour sustained with a burst
// of 100, conservative against the 5000 an hour primary limit. The
// installation budget workflow is the real control. This only stops one
// client from running away.
const (
	defaultRateLimit rate.Limit = 4500.0 / 3600.0
	defaultRateBurst            = 100
)

// defaultTransport is the base transport for clients built without an
// injected HTTP client: one pool shared by every client, like
// http.DefaultTransport, but owned by this package. httptest's
// Server.Close calls http.DefaultTransport.CloseIdleConnections, which
// breaks a parallel test's connection as it is reused, and a POST is not
// retried.
var defaultTransport = newDefaultTransport()

func newDefaultTransport() http.RoundTripper {
	if t, ok := http.DefaultTransport.(*http.Transport); ok {
		return t.Clone()
	}
	return http.DefaultTransport
}

func buildGoGitHubClient(httpClient *http.Client, baseURL string) (*gogithub.Client, error) {
	httpClient.Transport = traced(httpClient.Transport)
	gh := gogithub.NewClient(httpClient)
	if baseURL == "" || isPublicGitHub(baseURL) {
		return gh, nil
	}
	out, err := gh.WithEnterpriseURLs(baseURL, baseURL)
	if err != nil {
		return nil, fmt.Errorf("github: enterprise base URL: %w", err)
	}
	return out, nil
}

// isPublicGitHub reports whether baseURL points at api.github.com, in
// which case go-github's WithEnterpriseURLs would wrongly prepend
// /api/v3/ to every path.
func isPublicGitHub(baseURL string) bool {
	switch strings.TrimRight(baseURL, "/") {
	case "https://api.github.com", "http://api.github.com":
		return true
	}
	return false
}

// tokenTransport sets "Authorization: Bearer <token>" on every request.
type tokenTransport struct {
	token string
	base  http.RoundTripper
}

func (t *tokenTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	req2 := req.Clone(req.Context())
	req2.Header.Set("Authorization", "Bearer "+t.token)
	return t.base.RoundTrip(req2)
}
