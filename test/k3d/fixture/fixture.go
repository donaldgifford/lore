// Package fixture is the GitHub the k3d suite (test/k3d) runs lore
// against: what is on the standalone fake when it starts, and the levers
// the suite pulls on it from outside the cluster.
//
// In the in-process suite (test/e2e) a test holds the fake and calls its
// methods. In k3d the fake is a pod (test/fakegithub/cmd/fakegithub), so
// the same things are HTTP requests under /_fake/: Admin serves them and
// Client makes them.
package fixture

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/donaldgifford/lore/test/fakegithub"
)

// What the fake is given, and the chart's values name (test/k3d/values.yaml).
const (
	Account   = "acme"
	AccountID = 9000
	// AppID is the fake's default App.
	AppID = 1
	// Seeded is how many pull requests acme/api has when the fake
	// starts, numbered from 1. Each is alice's and asks for bob's review.
	Seeded = 3
)

// The people. Alice administers lore and writes the pull requests; bob
// may sign in and reads acme/api.
var (
	Alice = fakegithub.User{ID: 1, Login: "alice"}
	Bob   = fakegithub.User{ID: 2, Login: "bob"}
)

// The installation and its one repository.
var (
	Installation = fakegithub.Installation{
		ID: 100, Account: Account, AccountID: AccountID, AccountType: fakegithub.TypeOrganization,
	}
	API = fakegithub.Repo{
		ID: 1, Owner: Account, OwnerID: AccountID, OwnerType: fakegithub.TypeOrganization,
		Name: "api", Private: true, DefaultBranch: "main",
	}
)

// Head is the head commit of pull request number.
func Head(number int) string { return fmt.Sprintf("%040x", 0xf1c000+number) }

// pull is pull request number of acme/api as it is opened.
func pull(number int, at time.Time) fakegithub.PR {
	return fakegithub.PR{
		RepoID: API.ID, Number: number, Title: fmt.Sprintf("Change %d", number), Author: Alice,
		BaseRef: "main", BaseSHA: Head(0), HeadRef: fmt.Sprintf("change-%d", number), HeadSHA: Head(number),
		RequestedUsers: []fakegithub.User{Bob}, CreatedAt: at, UpdatedAt: at,
	}
}

// Seed puts the fixture on s.
func Seed(s *fakegithub.Server) {
	s.SetInstallations(Installation)
	s.SetRepos(API)
	s.SetPeople(
		fakegithub.Person{User: Alice, Roles: map[int64]string{API.ID: fakegithub.RolePush}},
		fakegithub.Person{User: Bob, Roles: map[int64]string{API.ID: fakegithub.RolePull}},
	)
	at := time.Now().UTC().Add(-time.Hour).Truncate(time.Second)
	for number := 1; number <= Seeded; number++ {
		s.PutPull(pull(number, at))
	}
}

// The levers, under the fake's own prefix so they are no path of GitHub's.
const (
	prefix      = "/_fake"
	pathHealth  = prefix + "/healthz"
	pathInstall = prefix + "/install"
	pathSignIn  = prefix + "/sign-in"
	pathOpen    = prefix + "/open"
	pathWritten = prefix + "/written"
)

// Admin serves the levers for s, and s itself for every other path.
func Admin(s *fakegithub.Server) http.Handler {
	a := &admin{fake: s}
	mux := http.NewServeMux()
	mux.HandleFunc("GET "+pathHealth, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })
	mux.HandleFunc("POST "+pathInstall, a.install)
	mux.HandleFunc("POST "+pathSignIn, a.signIn)
	mux.HandleFunc("POST "+pathOpen, a.open)
	mux.HandleFunc("GET "+pathWritten, a.written)
	mux.Handle("/", s.Handler())
	return mux
}

type admin struct {
	fake *fakegithub.Server
}

// delivered answers with how lore took a delivery.
func delivered(w http.ResponseWriter, d *fakegithub.Delivery, err error) {
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if d.StatusCode < 200 || d.StatusCode > 299 {
		http.Error(w, fmt.Sprintf("lore answered the %s delivery with %d", d.Event, d.StatusCode), http.StatusBadGateway)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// install tells lore the App was installed on acme.
func (a *admin) install(w http.ResponseWriter, r *http.Request) {
	d, err := a.fake.Send(r.Context(), "installation",
		fakegithub.InstallationEvent("created", &Installation, Alice, API))
	delivered(w, &d, err)
}

// signIn sits a person at the browser: the next authorisation is theirs.
func (a *admin) signIn(w http.ResponseWriter, r *http.Request) {
	login := r.URL.Query().Get("login")
	if login == "" {
		http.Error(w, "sign-in needs a login", http.StatusBadRequest)
		return
	}
	a.fake.SignIn(login)
	w.WriteHeader(http.StatusNoContent)
}

// open opens a new pull request by alice and tells lore with a webhook.
func (a *admin) open(w http.ResponseWriter, r *http.Request) {
	number, err := strconv.Atoi(r.URL.Query().Get("number"))
	if err != nil || number <= Seeded {
		http.Error(w, fmt.Sprintf("open needs a number above %d", Seeded), http.StatusBadRequest)
		return
	}
	pr := pull(number, time.Now().UTC().Truncate(time.Second))
	a.fake.PutPull(pr)
	d, err := a.fake.Send(r.Context(), "pull_request",
		fakegithub.PullRequestEvent("opened", &API, Installation.ID, &pr, Alice))
	delivered(w, &d, err)
}

// written lists what people's tokens wrote.
func (a *admin) written(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(a.fake.Written()); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
	}
}

// Client pulls the levers of a fake at URL.
type Client struct {
	// URL is where the fake is reached, without a trailing slash.
	URL string
	// HTTP makes the requests; nil is http.DefaultClient.
	HTTP *http.Client
}

func (c *Client) do(ctx context.Context, method, path string, query url.Values) ([]byte, error) {
	target := strings.TrimSuffix(c.URL, "/") + path
	if len(query) > 0 {
		target += "?" + query.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, method, target, http.NoBody)
	if err != nil {
		return nil, fmt.Errorf("fixture: %s %s: %w", method, path, err)
	}
	client := c.HTTP
	if client == nil {
		client = http.DefaultClient
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("fixture: %s %s: %w", method, path, err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("fixture: %s %s: %w", method, path, err)
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return nil, fmt.Errorf("fixture: %s %s: %d: %s", method, path, resp.StatusCode, strings.TrimSpace(string(body)))
	}
	return body, nil
}

// Ready reports whether the fake answers.
func (c *Client) Ready(ctx context.Context) error {
	_, err := c.do(ctx, http.MethodGet, pathHealth, nil)
	return err
}

// Install delivers the installation event that starts the backfill.
func (c *Client) Install(ctx context.Context) error {
	_, err := c.do(ctx, http.MethodPost, pathInstall, nil)
	return err
}

// SignIn sits login at the browser.
func (c *Client) SignIn(ctx context.Context, login string) error {
	_, err := c.do(ctx, http.MethodPost, pathSignIn, url.Values{"login": {login}})
	return err
}

// Open opens pull request number and delivers its webhook.
func (c *Client) Open(ctx context.Context, number int) error {
	_, err := c.do(ctx, http.MethodPost, pathOpen, url.Values{"number": {strconv.Itoa(number)}})
	return err
}

// Written lists what people's tokens wrote to GitHub, oldest first.
func (c *Client) Written(ctx context.Context) ([]fakegithub.Written, error) {
	body, err := c.do(ctx, http.MethodGet, pathWritten, nil)
	if err != nil {
		return nil, err
	}
	var out []fakegithub.Written
	if err := json.Unmarshal(body, &out); err != nil {
		return nil, errors.Join(errors.New("fixture: decode what was written"), err)
	}
	return out, nil
}
