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
