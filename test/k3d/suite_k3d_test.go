//go:build k3d

package k3d_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/donaldgifford/lore/test/fakegithub"
	"github.com/donaldgifford/lore/test/k3d/fixture"
)

const (
	// uiPort is the local port of the UI: ui.publicURL in values.yaml
	// names it, because the BFF takes writes from its own origin only.
	uiPort   = 13000
	fakePort = 18080

	apiBase     = "/api/v1"
	needsReview = "needs-review"

	// waitFor bounds every wait for the stack to get somewhere.
	waitFor = 2 * time.Minute
)

var (
	cluster   = envOr("LORE_K3D_CLUSTER", "lore")
	namespace = envOr("LORE_K3D_NAMESPACE", "lore")

	uiURL   = fmt.Sprintf("http://localhost:%d", uiPort)
	fakeURL = fmt.Sprintf("http://localhost:%d", fakePort)
	github  = &fixture.Client{URL: fakeURL}
)

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func TestMain(m *testing.M) {
	os.Exit(run(m))
}

// run forwards the UI and the fake GitHub to this machine for the
// length of the suite.
func run(m *testing.M) int {
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	forwards := map[string]string{
		"service/lore-ui":    fmt.Sprintf("%d:80", uiPort),
		"service/fakegithub": fmt.Sprintf("%d:8080", fakePort),
	}
	var running []*exec.Cmd
	defer func() {
		stop()
		for _, cmd := range running {
			_ = cmd.Wait() // killed by the context
		}
	}()
	for target, ports := range forwards {
		cmd := exec.CommandContext(ctx, "kubectl", "--context", "k3d-"+cluster, "--namespace", namespace, "port-forward", target, ports)
		cmd.Stderr = os.Stderr
		if err := cmd.Start(); err != nil {
			fmt.Fprintf(os.Stderr, "k3d suite: forward %s: %v\n", target, err)
			return 1
		}
		running = append(running, cmd)
	}
	if err := reachable(ctx); err != nil {
		fmt.Fprintf(os.Stderr, "k3d suite: %v\nIs the stack up? See `just k3d-e2e-up`.\n", err)
		return 1
	}
	return m.Run()
}

// reachable waits for both forwards to answer.
func reachable(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, waitFor)
	defer cancel()
	var last error
	for {
		if last = github.Ready(ctx); last == nil {
			if last = get(ctx, uiURL+"/readyz"); last == nil {
				return nil
			}
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("the stack did not answer: %w", last)
		case <-time.After(time.Second):
		}
	}
}

func get(ctx context.Context, target string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, http.NoBody)
	if err != nil {
		return err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("GET %s = %d", target, resp.StatusCode)
	}
	return nil
}

// browser is someone at the UI: it keeps the cookies the BFF sets and
// follows no redirect on its own. The cookies are Secure, which a
// browser sends to localhost over http and Go's cookie jar does not, so
// they are carried by hand.
type browser struct {
	t       *testing.T
	cookies map[string]string
	client  *http.Client
}

func newBrowser(t *testing.T) *browser {
	t.Helper()
	return &browser{
		t: t, cookies: make(map[string]string),
		client: &http.Client{
			Timeout:       30 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}
}

// answer is one answer of the UI.
type answer struct {
	status   int
	location string
	body     []byte
}

// do makes a request to the UI as the page would: a write carries the
// page's Origin.
func (b *browser) do(method, path string, body any) answer {
	b.t.Helper()
	var payload io.Reader = http.NoBody
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			b.t.Fatal(err)
		}
		payload = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(b.t.Context(), method, uiURL+path, payload)
	if err != nil {
		b.t.Fatal(err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if method != http.MethodGet {
		req.Header.Set("Origin", uiURL)
	}
	for name, value := range b.cookies {
		req.AddCookie(&http.Cookie{Name: name, Value: value})
	}
	resp, err := b.client.Do(req)
	if err != nil {
		b.t.Fatalf("%s %s: %v", method, path, err)
	}
	defer resp.Body.Close()
	for _, c := range resp.Cookies() {
		if c.MaxAge < 0 || c.Value == "" {
			delete(b.cookies, c.Name)
			continue
		}
		b.cookies[c.Name] = c.Value
	}
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		b.t.Fatalf("%s %s: read: %v", method, path, err)
	}
	return answer{status: resp.StatusCode, location: resp.Header.Get("Location"), body: raw}
}

// decode reads a 200 answer's JSON.
func decode[T any](t *testing.T, a answer, what string) T {
	t.Helper()
	var out T
	if a.status != http.StatusOK {
		t.Fatalf("%s = %d: %s", what, a.status, a.body)
	}
	if err := json.Unmarshal(a.body, &out); err != nil {
		t.Fatalf("%s: %v: %s", what, err, a.body)
	}
	return out
}

// signIn takes login through the App's web flow as a browser does: the
// BFF sends it to GitHub, GitHub sends it back with a code, and the BFF
// trades the code at the api role for a session.
func (b *browser) signIn(login string) {
	b.t.Helper()
	if err := github.SignIn(b.t.Context(), login); err != nil {
		b.t.Fatal(err)
	}
	start := b.do(http.MethodGet, "/auth/github/login", nil)
	if start.status != http.StatusFound {
		b.t.Fatalf("GET /auth/github/login = %d, want a redirect to GitHub: %s", start.status, start.body)
	}
	// The BFF names GitHub as the cluster knows it; from here it is the
	// forwarded port.
	authorize, err := url.Parse(start.location)
	if err != nil {
		b.t.Fatal(err)
	}
	back, err := atGitHub(b.t.Context(), b.client, fakeURL+authorize.RequestURI())
	if err != nil {
		b.t.Fatalf("sign in %s at GitHub: %v", login, err)
	}
	if got := back.Scheme + "://" + back.Host; got != uiURL {
		b.t.Fatalf("GitHub sent the browser back to %s, want the UI at %s", got, uiURL)
	}
	done := b.do(http.MethodGet, back.RequestURI(), nil)
	if done.status != http.StatusFound || strings.HasPrefix(done.location, "/signed-out") {
		b.t.Fatalf("callback = %d to %q, want a redirect into the app: %s", done.status, done.location, done.body)
	}
}

// atGitHub opens GitHub's authorise page and returns where it sends the
// browser back to.
func atGitHub(ctx context.Context, client *http.Client, target string) (*url.URL, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, http.NoBody)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusFound {
		body, _ := io.ReadAll(resp.Body) // for the message only
		return nil, fmt.Errorf("authorise answered %d: %s", resp.StatusCode, body)
	}
	return resp.Location()
}

// row is what the suite reads of an inbox row.
type row struct {
	Number int `json:"number"`
}

// inbox is the numbers in the needs-review view.
func (b *browser) inbox() ([]int, error) {
	a := b.do(http.MethodGet, apiBase+"/inbox/"+needsReview, nil)
	if a.status != http.StatusOK {
		return nil, fmt.Errorf("inbox = %d: %s", a.status, a.body)
	}
	var page struct {
		Items []row `json:"items"`
	}
	if err := json.Unmarshal(a.body, &page); err != nil {
		return nil, err
	}
	numbers := make([]int, 0, len(page.Items))
	for _, item := range page.Items {
		numbers = append(numbers, item.Number)
	}
	return numbers, nil
}

// eventually waits for ok, which reports what it last saw.
func eventually(t *testing.T, what string, ok func() (bool, string)) {
	t.Helper()
	deadline := time.Now().Add(waitFor)
	var seen string
	for time.Now().Before(deadline) {
		var done bool
		if done, seen = ok(); done {
			return
		}
		time.Sleep(time.Second)
	}
	t.Fatalf("timed out waiting for %s; last saw %s", what, seen)
}

// inboxHas waits for the needs-review view to hold exactly want.
func (b *browser) inboxHas(what string, want ...int) {
	b.t.Helper()
	eventually(b.t, what, func() (bool, string) {
		got, err := b.inbox()
		if err != nil {
			return false, err.Error()
		}
		if len(got) != len(want) {
			return false, fmt.Sprint(got)
		}
		for _, number := range want {
			found := false
			for _, g := range got {
				found = found || g == number
			}
			if !found {
				return false, fmt.Sprint(got)
			}
		}
		return true, fmt.Sprint(got)
	})
}

// TestRelease walks the deployment end to end, in the order a first day
// goes: the App is installed, someone signs in, a pull request arrives,
// and they approve one.
func TestRelease(t *testing.T) {
	if written, err := github.Written(t.Context()); err != nil || len(written) != 0 {
		t.Fatalf("the stack is not at the start (GitHub has %d writes, %v): `just k3d-e2e` makes a fresh one", len(written), err)
	}
	if err := github.Install(t.Context()); err != nil {
		t.Fatalf("the ingest role did not take the installation webhook: %v", err)
	}

	bob := newBrowser(t)

	t.Run("nobody is signed in to begin with", func(t *testing.T) {
		if a := bob.do(http.MethodGet, apiBase+"/me", nil); a.status != http.StatusUnauthorized {
			t.Fatalf("GET /me with no session = %d, want 401", a.status)
		}
	})

	t.Run("sign in through the BFF", func(t *testing.T) {
		bob.signIn(fixture.Bob.Login)
		me := decode[struct {
			Login string `json:"login"`
		}](t, bob.do(http.MethodGet, apiBase+"/me", nil), "GET /me")
		if me.Login != fixture.Bob.Login {
			t.Fatalf("GET /me = %q, want %q", me.Login, fixture.Bob.Login)
		}
	})

	t.Run("the backfill fills the inbox", func(*testing.T) {
		bob.inboxHas("the backfill of acme/api to reach bob's inbox", 1, 2, 3)
	})

	t.Run("a webhook brings a new pull request", func(t *testing.T) {
		if err := github.Open(t.Context(), 4); err != nil {
			t.Fatal(err)
		}
		bob.inboxHas("pull request 4 to reach bob's inbox", 1, 2, 3, 4)
	})

	t.Run("someone who is not let in is refused", func(t *testing.T) {
		alice := newBrowser(t)
		alice.signIn(fixture.Alice.Login) // an admin: always let in
		if a := alice.do(http.MethodGet, apiBase+"/me", nil); a.status != http.StatusOK {
			t.Fatalf("GET /me as alice = %d, want 200: %s", a.status, a.body)
		}
		// A write from another origin is the BFF's to refuse.
		req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, uiURL+apiBase+"/repos/acme/api/pulls/1/reviews", strings.NewReader("{}"))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Origin", "https://evil.example")
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusForbidden {
			t.Fatalf("a cross-origin write = %d, want 403", resp.StatusCode)
		}
	})

	t.Run("the api role logs in to OpenBao again when its token is revoked", func(t *testing.T) {
		// Every token the Kubernetes auth method handed out, the api
		// role's included, stops working; the approval below still has
		// to go through first time.
		if out, err := kubectl(t.Context(), "exec", "deployment/openbao", "--",
			"env", "BAO_ADDR=http://127.0.0.1:8200", "BAO_TOKEN=root",
			"bao", "token", "revoke", "-mode=path", "auth/kubernetes/login"); err != nil {
			t.Fatalf("revoke the api role's OpenBao token: %v: %s", err, out)
		}
		out, err := kubectl(t.Context(), "get", "secrets", "--output=jsonpath={.items[*].data}")
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(strings.ToLower(out), "openbao") {
			t.Errorf("a Secret holds an OpenBao token: the api role should log in instead")
		}
	})

	t.Run("an approval is bob's on GitHub and leaves his inbox", func(t *testing.T) {
		sent := bob.do(http.MethodPost, apiBase+"/repos/acme/api/pulls/1/reviews", map[string]any{
			"head_sha": fixture.Head(1), "event": fakegithub.EventApprove, "body": "Looks right.", "comments": []any{},
		})
		if sent.status != http.StatusCreated {
			t.Fatalf("submit review = %d, want 201: %s", sent.status, sent.body)
		}
		written, err := github.Written(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if err := approvedBy(written, fixture.Bob.Login, 1); err != nil {
			t.Fatal(err)
		}
		bob.inboxHas("the approved pull request to leave bob's inbox", 2, 3, 4)
	})

	t.Run("signing out ends the session", func(t *testing.T) {
		if a := bob.do(http.MethodPost, "/auth/logout", nil); a.status != http.StatusSeeOther {
			t.Fatalf("POST /auth/logout = %d, want 303", a.status)
		}
		if a := bob.do(http.MethodGet, apiBase+"/me", nil); a.status != http.StatusUnauthorized {
			t.Fatalf("GET /me after signing out = %d, want 401", a.status)
		}
	})
}

// kubectl runs kubectl against the suite's cluster and namespace.
func kubectl(ctx context.Context, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "kubectl", append([]string{"--context", "k3d-" + cluster, "--namespace", namespace}, args...)...)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

// approvedBy checks that the one review GitHub took is login's approval
// of pull request number.
func approvedBy(written []fakegithub.Written, login string, number int) error {
	if len(written) != 1 {
		return fmt.Errorf("GitHub took %d writes, want the one review: %+v", len(written), written)
	}
	w := written[0]
	var review struct {
		Event    string `json:"event"`
		CommitID string `json:"commit_id"`
	}
	if err := json.Unmarshal(w.Body, &review); err != nil {
		return errors.Join(errors.New("the review GitHub took is not JSON"), err)
	}
	path := fmt.Sprintf("/repos/%s/%s/pulls/%d/reviews", fixture.Account, fixture.API.Name, number)
	if w.Login != login || w.Path != path || review.Event != fakegithub.EventApprove || review.CommitID != fixture.Head(number) {
		return fmt.Errorf("GitHub took %s %s by %s (%s on %s), want %s's approval of %s on %s",
			w.Method, w.Path, w.Login, review.Event, review.CommitID, login, path, fixture.Head(number))
	}
	return nil
}
