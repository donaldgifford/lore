package act

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/donaldgifford/lore/internal/auth"
	"github.com/donaldgifford/lore/internal/github/internal/seam"
	"github.com/donaldgifford/lore/internal/github/user"
	"github.com/donaldgifford/lore/internal/platform/github"
	"github.com/donaldgifford/lore/internal/tokens"
)

// ErrNotSignedIn is returned by As for anyone who did not come through
// sign-in.
var ErrNotSignedIn = errors.New("not a signed-in person")

// Review events, as GitHub names them.
const (
	EventApprove        = "APPROVE"
	EventRequestChanges = "REQUEST_CHANGES"
	EventComment        = "COMMENT"
)

// Client writes to GitHub as one person. As lends one.
type Client struct {
	gh *github.Client
}

// As calls fn with a Client that writes as p, on the token p was issued
// when they signed in, refreshed if it has to be. Someone who has
// revoked the App is signed out, and As returns tokens.ErrRevoked.
//
// fn runs a second time when GitHub refuses the token and a newer one
// is found: nothing was written the first time. A caller records its
// intent before As and the result after, not inside fn.
func As(ctx context.Context, src *tokens.Source, p *auth.Person, fn func(context.Context, *Client) error) error {
	// A Person made outside package auth has no login: only sign-in
	// sets it.
	if src == nil || p == nil || p.ID == 0 || p.Login() == "" {
		return ErrNotSignedIn
	}
	return src.Do(ctx, p.ID, func(ctx context.Context, uc *user.Client) error {
		return fn(ctx, &Client{gh: uc.Raw(seam.Key{})})
	})
}

// ReviewComment is a comment on lines of a pull request's diff, sent
// with a review.
type ReviewComment struct {
	Path string `json:"path"`
	Body string `json:"body"`
	// Line is the last line commented on, in the file as Side has it.
	Line int    `json:"line"`
	Side string `json:"side"`
	// StartLine and StartSide are set for a comment on several lines.
	StartLine int    `json:"start_line,omitempty"`
	StartSide string `json:"start_side,omitempty"`
}

// Review is a review to submit.
type Review struct {
	// CommitID is the head commit the person was shown. GitHub records
	// the review against it, whatever the head is by then.
	CommitID string `json:"commit_id"`
	// Event is EventApprove, EventRequestChanges or EventComment.
	Event    string          `json:"event"`
	Body     string          `json:"body,omitempty"`
	Comments []ReviewComment `json:"comments,omitempty"`
}

// Written is what GitHub made of a write.
type Written struct {
	ID int64 `json:"id"`
	// URL is its page on GitHub.
	URL string `json:"html_url"`
	// State is a review's state, such as APPROVED.
	State string `json:"state"`
	// SubmittedAt is set for a review and CreatedAt for a comment.
	SubmittedAt time.Time `json:"submitted_at"`
	CreatedAt   time.Time `json:"created_at"`
}

// CreateReview submits a review of a pull request, in one request: the
// event, the body and the line comments together.
func (c *Client) CreateReview(ctx context.Context, owner, repo string, number int, r *Review) (*Written, error) {
	if r.CommitID == "" {
		return nil, errors.New("act: a review names the commit the person was shown")
	}
	return c.post(ctx, fmt.Sprintf("repos/%s/%s/pulls/%d/reviews", owner, repo, number), r)
}

// CreateIssueComment adds a comment to a pull request's conversation.
func (c *Client) CreateIssueComment(ctx context.Context, owner, repo string, number int, body string) (*Written, error) {
	in := struct {
		Body string `json:"body"`
	}{Body: body}
	return c.post(ctx, fmt.Sprintf("repos/%s/%s/issues/%d/comments", owner, repo, number), &in)
}

func (c *Client) post(ctx context.Context, path string, body any) (*Written, error) {
	var out Written
	if _, err := c.gh.Do(ctx, http.MethodPost, path, body, &out, ""); err != nil {
		return nil, err
	}
	return &out, nil
}
