package github

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"

	ghinstallation "github.com/bradleyfalzon/ghinstallation/v2"
	gogithub "github.com/google/go-github/v62/github"
)

// Error classes. Every error a client returns wraps exactly one of them,
// so callers decide what to do without importing go-github's types.
var (
	// ErrTransient is a failure worth retrying: a 5xx, or a rate limit.
	ErrTransient = errors.New("github: transient error")
	// ErrPermanent is a failure a retry will not fix.
	ErrPermanent = errors.New("github: permanent error")
	// ErrUnauthorized is a 401: the token is expired, revoked or wrong.
	ErrUnauthorized = errors.New("github: unauthorized")
	// ErrForbidden is a 403 that is not a rate limit: GitHub refused the
	// caller this action.
	ErrForbidden = errors.New("github: forbidden")
	// ErrNotFound is a 404. GitHub also answers 404 for a private
	// resource the caller cannot see.
	ErrNotFound = errors.New("github: not found")
	// ErrInstallationGone means GitHub no longer has the installation a
	// token was requested for.
	ErrInstallationGone = errors.New("github: installation gone")
	// ErrTokenPermissions means GitHub refused the permissions requested
	// for an installation token: the App does not hold one of them.
	ErrTokenPermissions = errors.New("github: token permissions refused")
	// ErrUnprocessable is a 422: the request was understood and refused,
	// such as a review on a commit that is no longer the head.
	ErrUnprocessable = errors.New("github: unprocessable")
)

// RateLimitedError is returned when GitHub asked the caller to slow down.
// It wraps ErrTransient.
type RateLimitedError struct {
	// RetryAfter is how long GitHub asked the caller to wait. Zero means
	// it did not say.
	RetryAfter time.Duration
	// Secondary is true for a secondary (abuse) limit, which is about
	// pace and not about the hourly budget.
	Secondary bool
	// Cause is the underlying error, kept for logs.
	Cause error
}

// Error implements error.
func (e *RateLimitedError) Error() string {
	if e.RetryAfter > 0 {
		return "github: rate limited, retry after " + e.RetryAfter.String()
	}
	return "github: rate limited"
}

// Unwrap reports ErrTransient, so errors.Is(err, ErrTransient) holds, and
// the cause, so GitHub's own message stays reachable.
func (e *RateLimitedError) Unwrap() []error {
	if e.Cause == nil {
		return []error{ErrTransient}
	}
	return []error{ErrTransient, e.Cause}
}

// Message returns GitHub's own message for err, such as "Resource not
// accessible by integration", or "" when err carries none. It is what a
// person is shown when GitHub refuses their action.
func Message(err error) string {
	if er, ok := errors.AsType[*gogithub.ErrorResponse](err); ok {
		msg := er.Message
		for _, e := range er.Errors {
			if e.Message != "" {
				msg += ": " + e.Message
			}
		}
		return msg
	}
	if er, ok := errors.AsType[*gogithub.RateLimitError](err); ok {
		return er.Message
	}
	if er, ok := errors.AsType[*gogithub.AbuseRateLimitError](err); ok {
		return er.Message
	}
	return ""
}

// mintGone reports whether err is the installation transport's token mint
// answered 404: GitHub no longer has the installation.
func mintGone(err error) bool {
	he, ok := errors.AsType[*ghinstallation.HTTPError](err)
	return ok && he.Response != nil && he.Response.StatusCode == http.StatusNotFound
}

// classifyErr converts a go-github response and error into one of the
// error classes.
func classifyErr(resp *gogithub.Response, err error) error {
	if err == nil {
		return nil
	}
	if mintGone(err) {
		return fmt.Errorf("%w: %w", ErrInstallationGone, err)
	}
	if rateErr, ok := errors.AsType[*gogithub.RateLimitError](err); ok {
		// The time until the reset, never negative. Reset is a moment,
		// not a count of seconds.
		var retry time.Duration
		if !rateErr.Rate.Reset.IsZero() {
			retry = max(0, time.Until(rateErr.Rate.Reset.Time).Round(time.Second))
		}
		return &RateLimitedError{RetryAfter: retry, Cause: err}
	}
	if abuseErr, ok := errors.AsType[*gogithub.AbuseRateLimitError](err); ok {
		var retry time.Duration
		if abuseErr.RetryAfter != nil {
			retry = max(0, *abuseErr.RetryAfter)
		}
		return &RateLimitedError{RetryAfter: retry, Secondary: true, Cause: err}
	}
	if resp == nil {
		return fmt.Errorf("%w: %w", ErrTransient, err)
	}
	switch code := resp.StatusCode; {
	case code == http.StatusUnauthorized:
		return fmt.Errorf("%w: %w", ErrUnauthorized, err)
	case code == http.StatusForbidden:
		return fmt.Errorf("%w: %w", ErrForbidden, err)
	case code == http.StatusNotFound:
		return fmt.Errorf("%w: %w", ErrNotFound, err)
	case code == http.StatusUnprocessableEntity:
		return fmt.Errorf("%w: %w", ErrUnprocessable, err)
	case code == http.StatusTooManyRequests:
		// A 429 go-github did not type as a secondary limit still
		// carries GitHub's wait.
		return &RateLimitedError{RetryAfter: retryAfter(resp.Header), Secondary: true, Cause: err}
	case code >= http.StatusInternalServerError:
		return fmt.Errorf("%w: %w", ErrTransient, err)
	}
	return fmt.Errorf("%w: %w", ErrPermanent, err)
}

// retryAfter reads a Retry-After header in seconds, as GitHub sends it.
// It is zero when the header is absent, malformed or not positive.
func retryAfter(h http.Header) time.Duration {
	seconds, err := strconv.Atoi(h.Get("Retry-After"))
	if err != nil || seconds <= 0 {
		return 0
	}
	return time.Duration(seconds) * time.Second
}
