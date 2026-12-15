package github

import (
	"net/http"
	"testing"
)

func TestRoute(t *testing.T) {
	tests := []struct {
		path string
		want string
	}{
		{"/graphql", "/graphql"},
		{"/repos/acme/secret-api/pulls/7/files", "/repos/{}/{}/pulls/{n}/files"},
		{"/repos/acme/api/issues/7/labels/needs%20review", "/repos/{}/{}/issues/{n}/labels/{}"},
		{"/repos/acme/api/commits/0123456789abcdef0123456789abcdef01234567/status", "/repos/{}/{}/commits/{sha}/status"},
		{"/app/installations/42/access_tokens", "/app/installations/{n}/access_tokens"},
		{"/users/alice", "/users/{}"},
		{"/api/v3/repos/acme/api", "/api/v3/repos/{}/{}"},
	}
	for _, tt := range tests {
		t.Run(tt.path, func(t *testing.T) {
			req, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, "https://api.github.com"+tt.path, http.NoBody)
			if got := Route(req); got != tt.want {
				t.Errorf("Route(%s) = %s, want %s", tt.path, got, tt.want)
			}
		})
	}
}
