// Package read is lore's read-only GitHub client (ADR-0005). It is built
// from an installation token requested with Permissions, every one of
// them a read level, and it has no method that writes: the worker cannot
// change anything on GitHub because nothing it holds can.
//
// Pull requests are read over GraphQL, one query for everything a sync
// needs, and returned as the store's mutations. What people wrote
// (comments, reviews, review comments) is listed over REST in the shapes
// webhooks use, so both translate through package wire.
package read

import (
	"context"
	"fmt"
	"maps"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/donaldgifford/lore/internal/github/wire"
	"github.com/donaldgifford/lore/internal/platform/github"
)

// pageSize is how many items a REST listing asks for.
const pageSize = 100

// organization is the account type whose installation has the
// organisation Members permission.
const organization = "Organization"

// levelRead is the only access level a Client's token is asked for.
const levelRead = "read"

// Permissions is what an installation token for a Client is requested
// with: read on everything lore mirrors. The App holds write on pull
// requests and issues so that people's own tokens can use it (ADR-0005);
// a Client's token never does. An organisation's installation also has
// Members, for teams; a personal account's does not, and asking for it
// there is refused.
func Permissions(accountType string) map[string]string {
	perms := map[string]string{
		"metadata":      levelRead,
		"contents":      levelRead,
		"pull_requests": levelRead,
		"issues":        levelRead,
		"checks":        levelRead,
		"statuses":      levelRead,
	}
	if accountType == organization {
		perms["members"] = levelRead
	}
	return perms
}

// Client reads GitHub as an installation. It is safe for concurrent
// use.
type Client struct {
	gh *github.Client

	mu sync.Mutex
	// seen is what the answers so far said about the token's rate
	// limits.
	seen map[string]github.Reading
	at   time.Time
}

// New returns a Client on token, an installation token minted with
// Permissions. endpoint is the REST API base URL, empty for github.com.
func New(token, endpoint string, opts ...github.ClientOption) (*Client, error) {
	gh, err := github.NewClient(token, endpoint, opts...)
	if err != nil {
		return nil, err
	}
	return &Client{gh: gh, seen: make(map[string]github.Reading)}, nil
}

// Observed returns what the client's calls so far have said about the
// token's rate limits: the resources it has heard about, and when it
// last heard. Every answer GitHub gives carries the numbers, so the
// budget stays current without asking for them.
func (c *Client) Observed() github.Readings {
	c.mu.Lock()
	defer c.mu.Unlock()
	return github.Readings{Resources: maps.Clone(c.seen), ObservedAt: c.at}
}

// spent records what a GraphQL answer said was left.
func (c *Client) spent(cost Cost) {
	if cost.ResetAt.IsZero() {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	r := c.seen[github.ResourceGraphQL]
	r.Remaining, r.Reset = cost.Remaining, cost.ResetAt
	c.seen[github.ResourceGraphQL] = r
	c.at = time.Now().UTC()
}

// heard records the rate limit headers of a REST answer.
func (c *Client) heard(h http.Header) {
	if res := h.Get("X-RateLimit-Resource"); res != "" && res != github.ResourceCore {
		return
	}
	limit, err1 := strconv.Atoi(h.Get("X-RateLimit-Limit"))
	remaining, err2 := strconv.Atoi(h.Get("X-RateLimit-Remaining"))
	reset, err3 := strconv.ParseInt(h.Get("X-RateLimit-Reset"), 10, 64)
	if err1 != nil || err2 != nil || err3 != nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.seen[github.ResourceCore] = github.Reading{Limit: limit, Remaining: remaining, Reset: time.Unix(reset, 0).UTC()}
	c.at = time.Now().UTC()
}

// RateLimit reads the token's rate limits. The call costs nothing.
func (c *Client) RateLimit(ctx context.Context) (*github.Readings, error) {
	return c.gh.ReadRateLimit(ctx)
}

// list reads one page of a REST listing into out and returns the next
// page number, 0 after the last.
func (c *Client) list(ctx context.Context, path string, page int, out any) (next int, err error) {
	if page < 1 {
		page = 1
	}
	resp, err := c.gh.Do(ctx, http.MethodGet, fmt.Sprintf("%s?per_page=%d&page=%d", path, pageSize, page), nil, out, "")
	if resp != nil {
		c.heard(resp.Header)
	}
	if err != nil {
		return 0, err
	}
	return resp.NextPage, nil
}

// Repositories lists one page of the repositories the installation
// covers.
func (c *Client) Repositories(ctx context.Context, page int) (repos []wire.Repository, next int, err error) {
	var out struct {
		Repositories []wire.Repository `json:"repositories"`
	}
	next, err = c.list(ctx, "installation/repositories", page, &out)
	return out.Repositories, next, err
}

// IssueComments lists one page of a pull request's conversation.
func (c *Client) IssueComments(
	ctx context.Context, owner, name string, number, page int,
) (comments []wire.IssueComment, next int, err error) {
	next, err = c.list(ctx, fmt.Sprintf("repos/%s/%s/issues/%d/comments", owner, name, number), page, &comments)
	return comments, next, err
}

// Reviews lists one page of a pull request's reviews.
func (c *Client) Reviews(
	ctx context.Context, owner, name string, number, page int,
) (reviews []wire.Review, next int, err error) {
	next, err = c.list(ctx, fmt.Sprintf("repos/%s/%s/pulls/%d/reviews", owner, name, number), page, &reviews)
	return reviews, next, err
}

// ReviewComments lists one page of a pull request's comments on the
// diff.
func (c *Client) ReviewComments(
	ctx context.Context, owner, name string, number, page int,
) (comments []wire.ReviewComment, next int, err error) {
	next, err = c.list(ctx, fmt.Sprintf("repos/%s/%s/pulls/%d/comments", owner, name, number), page, &comments)
	return comments, next, err
}

// Teams lists one page of an organisation's teams.
func (c *Client) Teams(ctx context.Context, org string, page int) (teams []wire.Team, next int, err error) {
	next, err = c.list(ctx, fmt.Sprintf("orgs/%s/teams", org), page, &teams)
	return teams, next, err
}

// TeamMembers lists one page of a team's members.
func (c *Client) TeamMembers(ctx context.Context, org, slug string, page int) (members []wire.User, next int, err error) {
	next, err = c.list(ctx, fmt.Sprintf("orgs/%s/teams/%s/members", org, slug), page, &members)
	return members, next, err
}
