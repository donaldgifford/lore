package observability

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"
)

// allowedLabels are the only labels lore's own series may carry. None of
// them can name a repository, an owner, an account or a login (DESIGN-0001
// § Observability): a label added to an instrument has to be added here,
// on purpose.
var allowedLabels = map[string]bool{
	"app": true, "event": true, "outcome": true, "class": true, "operation": true,
	"result": true, "mode": true, "action": true, "le": true,
}

var seriesRE = regexp.MustCompile(`^(lore_[a-z_]+)\{([^}]*)\}`)

func TestNoLabelNamesAPersonOrRepository(t *testing.T) {
	mp, handler, err := NewMeterProvider()
	if err != nil {
		t.Fatal(err)
	}
	m, err := NewMetrics(mp)
	if err != nil {
		t.Fatal(err)
	}
	// Every instrument, once.
	m.Webhook("home", "pull_request", "applied")
	m.WebhookApplied(time.Millisecond)
	m.Synced("live", time.Second)
	m.GraphQL("Thread", 1)
	m.VisibilityLookup("fresh")
	m.VisibilityRefresh("blocking", "ok", time.Second)
	m.Action("comment", "done")
	m.SecondaryPause()
	m.TokenRefresh("refreshed")
	if err := m.ObserveOutbox(func(context.Context) (int64, error) { return 0, nil }); err != nil {
		t.Fatal(err)
	}

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/metrics", http.NoBody))
	body, _ := io.ReadAll(rec.Body)

	seen := map[string]bool{}
	for line := range strings.Lines(string(body)) {
		match := seriesRE.FindStringSubmatch(line)
		if match == nil {
			continue
		}
		seen[match[1]] = true
		for pair := range strings.SplitSeq(match[2], ",") {
			name, _, _ := strings.Cut(pair, "=")
			if name != "" && !allowedLabels[name] {
				t.Errorf("%s has the label %q, which is not on the list of labels that cannot name anyone", match[1], name)
			}
		}
	}
	for _, name := range []string{
		MetricWebhooks, MetricVisibilityLookups, MetricVisibilityRefreshes, MetricActions, MetricTokenRefreshes,
	} {
		if !seen[name] {
			t.Errorf("%s was not exported", name)
		}
	}
}
