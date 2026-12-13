package user

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/donaldgifford/lore/internal/github/internal/seam"
	"github.com/donaldgifford/lore/internal/github/wire"
	"github.com/donaldgifford/lore/internal/platform/github"
)

// pageSize is how many items a listing asks for.
const pageSize = 100

// Client reads GitHub as one person.
type Client struct {
	gh *github.Client
}

// New returns a Client on a person's access token. endpoint is the REST
// API base URL, empty for github.com.
func New(accessToken, endpoint string, opts ...github.ClientOption) (*Client, error) {
	gh, err := github.NewClient(accessToken, endpoint, opts...)
	if err != nil {
		return nil, err
	}
	return &Client{gh: gh}, nil
}

// Raw returns the client under c, which can send any request as the
// person. It takes a seam.Key so that only a package under
// internal/github can ask: package act does, for the writes, and no one
// else should.
func (c *Client) Raw(seam.Key) *github.Client { return c.gh }

// User reads who the token belongs to.
func (c *Client) User(ctx context.Context) (*wire.User, error) {
	var u wire.User
	if _, err := c.gh.Do(ctx, http.MethodGet, "user", nil, &u, ""); err != nil {
		return nil, err
	}
	if u.ID == 0 || u.Login == "" {
		return nil, errors.New("github: GET /user answered with no account")
	}
	return &u, nil
}

// Permissions is what GitHub says a person may do in a repository.
type Permissions struct {
	Pull     bool `json:"pull"`
	Triage   bool `json:"triage"`
	Push     bool `json:"push"`
	Maintain bool `json:"maintain"`
	Admin    bool `json:"admin"`
}

// Repo is a repository GitHub lists for a person, with what they may do
// in it.
type Repo struct {
	ID          int64       `json:"id"`
	Permissions Permissions `json:"permissions"`
}

// Installations lists the ids of the App's installations the person can
// reach.
func (c *Client) Installations(ctx context.Context) ([]int64, error) {
	var ids []int64
	for page := 1; page != 0; {
		var out struct {
			Installations []struct {
				ID int64 `json:"id"`
			} `json:"installations"`
		}
		resp, err := c.gh.Do(ctx, http.MethodGet, fmt.Sprintf("user/installations?per_page=%d&page=%d", pageSize, page), nil, &out, "")
		if err != nil {
			return nil, err
		}
		for _, in := range out.Installations {
			ids = append(ids, in.ID)
		}
		page = resp.NextPage
	}
	return ids, nil
}

// Repositories lists the repositories of one installation that GitHub
// shows the person: the ones they hold a role on.
func (c *Client) Repositories(ctx context.Context, installationID int64) ([]Repo, error) {
	var repos []Repo
	for page := 1; page != 0; {
		var out struct {
			Repositories []Repo `json:"repositories"`
		}
		path := fmt.Sprintf("user/installations/%d/repositories?per_page=%d&page=%d", installationID, pageSize, page)
		resp, err := c.gh.Do(ctx, http.MethodGet, path, nil, &out, "")
		if err != nil {
			return nil, err
		}
		repos = append(repos, out.Repositories...)
		page = resp.NextPage
	}
	return repos, nil
}

// MemberOf reports whether the person is an active member of an
// organisation. An organisation that hides the answer from the App is
// one they are not known to be a member of.
func (c *Client) MemberOf(ctx context.Context, org string) (bool, error) {
	var out struct {
		State string `json:"state"`
	}
	_, err := c.gh.Do(ctx, http.MethodGet, "user/memberships/orgs/"+org, nil, &out, "")
	switch {
	case errors.Is(err, github.ErrNotFound), errors.Is(err, github.ErrForbidden):
		return false, nil
	case err != nil:
		return false, err
	}
	return out.State == "active", nil
}
