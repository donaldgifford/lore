package fixture_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/donaldgifford/lore/test/fakegithub"
	"github.com/donaldgifford/lore/test/k3d/fixture"
)

// hooks records the webhooks lore would receive.
type hooks struct {
	mu     sync.Mutex
	events []string
	status int
}

func (h *hooks) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.events = append(h.events, r.Header.Get("X-GitHub-Event"))
	w.WriteHeader(h.status)
}

func (h *hooks) seen() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]string(nil), h.events...)
}

func start(t *testing.T, status int) (*fakegithub.Server, *fixture.Client, *hooks) {
	t.Helper()
	fake, err := fakegithub.NewFake()
	if err != nil {
		t.Fatal(err)
	}
	fixture.Seed(fake)
	lore := &hooks{status: status}
	receiver := httptest.NewServer(lore)
	t.Cleanup(receiver.Close)
	fake.SetWebhookURL(receiver.URL)
	srv := httptest.NewServer(fixture.Admin(fake))
	t.Cleanup(srv.Close)
	return fake, &fixture.Client{URL: srv.URL, HTTP: srv.Client()}, lore
}

func TestSeed(t *testing.T) {
	fake, _, _ := start(t, http.StatusAccepted)
	for number := 1; number <= fixture.Seeded; number++ {
		pr, ok := fake.Pull(fixture.API.ID, number)
		if !ok {
			t.Fatalf("Pull(%d) is missing after Seed", number)
		}
		if pr.HeadSHA != fixture.Head(number) || pr.Author != fixture.Alice {
			t.Errorf("Pull(%d) = head %q by %q, want %q by alice", number, pr.HeadSHA, pr.Author.Login, fixture.Head(number))
		}
	}
	if got := fake.ReviewRequested(fixture.Bob.Login); len(got) != fixture.Seeded {
		t.Errorf("ReviewRequested(bob) = %d pull requests, want %d", len(got), fixture.Seeded)
	}
}

func TestLevers(t *testing.T) {
	fake, client, lore := start(t, http.StatusAccepted)
	ctx := t.Context()

	if err := client.Ready(ctx); err != nil {
		t.Fatalf("Ready() = %v", err)
	}
	if err := client.Install(ctx); err != nil {
		t.Fatalf("Install() = %v", err)
	}
	if err := client.Open(ctx, fixture.Seeded+1); err != nil {
		t.Fatalf("Open() = %v", err)
	}
	if got := lore.seen(); len(got) != 2 || got[0] != "installation" || got[1] != "pull_request" {
		t.Errorf("lore received %v, want installation then pull_request", got)
	}
	if _, ok := fake.Pull(fixture.API.ID, fixture.Seeded+1); !ok {
		t.Error("Open() put no pull request on GitHub")
	}
	if err := client.Open(ctx, 1); err == nil {
		t.Error("Open(1) = nil, want an error: the number is seeded")
	}
	if err := client.SignIn(ctx, ""); err == nil {
		t.Error(`SignIn("") = nil, want an error`)
	}
	if err := client.SignIn(ctx, fixture.Bob.Login); err != nil {
		t.Errorf("SignIn(bob) = %v", err)
	}
	written, err := client.Written(ctx)
	if err != nil || len(written) != 0 {
		t.Errorf("Written() = %v, %v, want nothing yet", written, err)
	}
}

func TestLeverFailsWhenLoreRefusesTheDelivery(t *testing.T) {
	_, client, _ := start(t, http.StatusUnauthorized)
	if err := client.Install(t.Context()); err == nil {
		t.Error("Install() = nil, want an error: lore answered 401")
	}
}

func TestAdminServesGitHubToo(t *testing.T) {
	fake, err := fakegithub.NewFake()
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(fixture.Admin(fake))
	t.Cleanup(srv.Close)
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, srv.URL+"/user", http.NoBody)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var body struct {
		Message string `json:"message"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatalf("GET /user: not GitHub's JSON: %v", err)
	}
	if resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("GET /user without a token = %d, want 401 from the fake", resp.StatusCode)
	}
}
