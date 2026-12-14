package api

import (
	"context"
	"encoding/json"
	"net/http"

	"github.com/donaldgifford/lore/internal/api/gen"
)

const problemContentType = "application/problem+json"

// Code is a problem's stable machine-readable code. The set is open:
// clients treat an unknown code as opaque.
type Code string

// Problem codes.
const (
	CodeBadRequest      Code = "bad_request"
	CodeUnauthenticated Code = "unauthenticated"
	CodeForbidden       Code = "forbidden"
	CodeNotFound        Code = "not_found"
	CodeConflict        Code = "conflict"
	CodeHeadMoved       Code = "head_moved"
	CodeGitHubRefused   Code = "github_refused"
	CodeRateLimited     Code = "rate_limited"
	CodeUnavailable     Code = "unavailable"
	CodeInternal        Code = "internal"
)

// problem builds an RFC 9457 problem of type about:blank.
func problem(ctx context.Context, status int, code Code, detail string) gen.Problem {
	p := gen.Problem{Type: "about:blank", Title: http.StatusText(status), Status: status, Code: string(code)}
	if detail != "" {
		p.Detail = &detail
	}
	if id := requestIDFrom(ctx); id != "" {
		p.RequestId = &id
	}
	return p
}

// WriteProblem writes an RFC 9457 problem response.
func WriteProblem(w http.ResponseWriter, r *http.Request, status int, code Code, detail string) {
	w.Header().Set("Content-Type", problemContentType)
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(problem(r.Context(), status, code, detail)); err != nil {
		// The status is already sent. The client sees a short body.
		return
	}
}
