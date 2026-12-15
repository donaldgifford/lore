package e2e_test

import (
	"net/http"
	"slices"
	"testing"

	"github.com/donaldgifford/lore/internal/api/gen"
)

// probe is one call the visibility harness makes as a signed-in person.
type probe struct {
	method string
	// path is under the API's base path.
	path string
	// body is the JSON a write sends.
	body string
	// status is what the outsider gets, and 200 when zero. A probe that
	// names the private repository answers 404 whether or not it exists.
	status int
}

// canaryPull is a pull request in the private repository the harness
// seeds, and publicPull one in a repository everyone sees.
const (
	canaryPull   = "/repos/acme/" + canaryRepo + "/pulls/1"
	publicPull   = "/repos/acme/web/pulls/1"
	canaryThread = "/repos/acme/" + canaryRepo + "/threads/1"
	publicThread = "/repos/acme/web/threads/1"
	probeHead    = "d31467b0000000000000000000000000000000aa"
	draftBody    = `{"head_sha":"` + probeHead + `","body":"a draft","comments":[{"id":"c","path":"a.go","side":"RIGHT","line":1,"body":"x"}]}`
	viewedBody   = `{"head_sha":"` + probeHead + `","path":"a.go","viewed":true}`
	reviewBody   = `{"head_sha":"` + probeHead + `","event":"COMMENT","body":"a review","comments":[]}`
)

// both is a read of the public pull request, which answers, and of the
// canary, which must answer as a pull request that does not exist.
func both(suffix string) []probe {
	return []probe{
		{method: http.MethodGet, path: publicPull + suffix},
		{method: http.MethodGet, path: canaryPull + suffix, status: http.StatusNotFound},
		// GitHub matches names without regard to case, and so does lore.
		{method: http.MethodGet, path: "/repos/ACME/" + canaryRepo + "/pulls/1" + suffix, status: http.StatusNotFound},
	}
}

// thread is both for the thread page's operations, with the entry
// paging the page takes: a thread that does not exist answers 404 before
// its query is looked at.
func thread(suffix string) []probe {
	return []probe{
		{method: http.MethodGet, path: publicThread + suffix},
		{method: http.MethodGet, path: canaryThread + suffix, status: http.StatusNotFound},
		{method: http.MethodGet, path: "/repos/ACME/" + canaryRepo + "/threads/1" + suffix, status: http.StatusNotFound},
		{method: http.MethodGet, path: "/repos/acme/" + canaryRepo + "/threads/2" + suffix, status: http.StatusNotFound},
	}
}

func write(suffix, body string) []probe {
	return []probe{
		{method: http.MethodPut, path: publicPull + suffix, body: body},
		{method: http.MethodPut, path: canaryPull + suffix, body: body, status: http.StatusNotFound},
	}
}

// probes is how the visibility harness calls each operation of
// api/openapi.yaml. An operation that returns anything about a thread or
// a repository belongs here, with the path pointing at the seeded
// private repository where it takes one.
var probes = map[string][]probe{
	"GetMeta": {{method: http.MethodGet, path: "/meta"}},
	"GetMe":   {{method: http.MethodGet, path: "/me"}},
	"GetInbox": {
		{method: http.MethodGet, path: "/inbox"},
		{method: http.MethodGet, path: "/inbox?owner=acme"},
		{method: http.MethodGet, path: "/inbox?owner=acme&repo=" + canaryRepo},
		{method: http.MethodGet, path: "/inbox?author=people"},
	},
	"ListViewRepositories": {
		{method: http.MethodGet, path: "/inbox/needs-review/repositories"},
		{method: http.MethodGet, path: "/inbox/changed-since/repositories"},
		{method: http.MethodGet, path: "/inbox/mine-attention/repositories"},
		{method: http.MethodGet, path: "/inbox/mine-waiting/repositories"},
		{method: http.MethodGet, path: "/inbox/mine-ready/repositories"},
		{method: http.MethodGet, path: "/inbox/mine-drafts/repositories"},
		{method: http.MethodGet, path: "/inbox/done/repositories"},
	},
	"ListView": {
		{method: http.MethodGet, path: "/inbox/needs-review"},
		{method: http.MethodGet, path: "/inbox/changed-since"},
		{method: http.MethodGet, path: "/inbox/mine-attention"},
		{method: http.MethodGet, path: "/inbox/mine-waiting"},
		{method: http.MethodGet, path: "/inbox/mine-ready"},
		{method: http.MethodGet, path: "/inbox/mine-drafts"},
		{method: http.MethodGet, path: "/inbox/done"},
		{method: http.MethodGet, path: "/inbox/needs-review?limit=1"},
		{method: http.MethodGet, path: "/inbox/needs-review?owner=acme&repo=" + canaryRepo},
		{method: http.MethodGet, path: "/inbox/done?repo=" + canaryRepo},
		{method: http.MethodGet, path: "/inbox/needs-review?author=people"},
		{method: http.MethodGet, path: "/inbox/needs-review?author=bots"},
	},
	"GetPull":            both(""),
	"GetDiff":            both("/diff"),
	"ListReviewComments": both("/comments"),
	"GetDraft":           both("/draft?head_sha=" + probeHead),
	"GetThread":          thread(""),
	"ListEntries":        append(thread("/entries"), thread("/entries?at=comment-1&limit=1")...),
	"SaveDraft":          write("/draft", draftBody),
	"SetViewed":          write("/viewed", viewedBody),
	// The two that write to GitHub are asked only of the canary: a
	// write to the public pull request would be a new review each time.
	"SubmitReview": {{method: http.MethodPost, path: canaryPull + "/reviews", body: reviewBody, status: http.StatusNotFound}},
	"Comment":      {{method: http.MethodPost, path: canaryPull + "/conversation", body: `{"body":"hello"}`, status: http.StatusNotFound}},
	// The status names and counts no repository, and its detail is for
	// admins.
	"GetStatus":     {{method: http.MethodGet, path: "/status"}},
	"GetSyncStatus": {{method: http.MethodGet, path: "/status/sync", status: http.StatusForbidden}},
	// Search, for both kinds: the canary's text, its name in repo:, its
	// labels and paths, and its number. Every answer holds both totals
	// and every facet.
	"Search": {
		{method: http.MethodGet, path: "/search?q=canarytext"},
		{method: http.MethodGet, path: "/search?q=canarytext&in=comments"},
		{method: http.MethodGet, path: "/search?q=public"},
		{method: http.MethodGet, path: "/search?q=public&in=comments&sort=created"},
		{method: http.MethodGet, path: "/search?q=change&sort=updated"},
		{method: http.MethodGet, path: "/search?q=repo:acme/" + canaryRepo},
		{method: http.MethodGet, path: "/search?q=repo:" + canaryRepo + "&in=comments"},
		{method: http.MethodGet, path: "/search?q=org:acme+is:pr"},
		{method: http.MethodGet, path: "/search?q=label:canarytext-label"},
		{method: http.MethodGet, path: "/search?q=label:canarytext-label&in=comments"},
		{method: http.MethodGet, path: "/search?q=path:canarytext"},
		{method: http.MethodGet, path: "/search?q=path:canarytext&in=comments"},
		{method: http.MethodGet, path: "/search?q=%231"},
		{method: http.MethodGet, path: "/search?q=acme/" + canaryRepo + "%231"},
	},
}

// canaryRepo is the name of the private repository the harness seeds.
const canaryRepo = "vault-canary-7f3"

// unprobed is the operations the harness does not call, each with why it
// cannot say anything about a repository.
var unprobed = map[string]string{
	"CreateSession": "takes a GitHub code and answers with the caller's own new session",
	"DeleteSession": "answers 204 with no body",
}

// TestEveryOperationIsProbed fails when api/openapi.yaml gains an
// operation the visibility harness does not know about: adding one
// without deciding how it is checked for leaks breaks the build.
func TestEveryOperationIsProbed(t *testing.T) {
	doc, err := gen.GetSpec()
	if err != nil {
		t.Fatalf("GetSpec() error = %v", err)
	}
	var documented []string
	for _, item := range doc.Paths.Map() {
		for _, op := range item.Operations() {
			documented = append(documented, op.OperationID)
		}
	}
	for _, id := range documented {
		_, probed := probes[id]
		_, exempt := unprobed[id]
		switch {
		case probed && exempt:
			t.Errorf("operation %s is both probed and exempt", id)
		case !probed && !exempt:
			t.Errorf("operation %s is not covered by the visibility harness: add it to probes, or to unprobed with the reason", id)
		}
	}
	for id := range probes {
		if !slices.Contains(documented, id) {
			t.Errorf("probes names %s, which api/openapi.yaml does not have", id)
		}
	}
	for id := range unprobed {
		if !slices.Contains(documented, id) {
			t.Errorf("unprobed names %s, which api/openapi.yaml does not have", id)
		}
	}
}
