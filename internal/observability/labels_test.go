package observability

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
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
	"result": true, "mode": true, "action": true, "le": true, "kind": true,
}

var seriesRE = regexp.MustCompile(`^(lore_[a-z_]+)(?:\{([^}]*)\})?\s`)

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
	m.OpenBaoLogin("ok")
	m.IndexWritten("batch", 1, []time.Duration{time.Second})
	m.IndexFailed("batch")
	m.IndexRebuilt(time.Now())
	m.IndexVerified(0, 0, 0, 0)
	m.Searched("threads", "ok", time.Second, time.Millisecond)
	if err := m.ObserveOutbox(func(context.Context) (map[string]int64, error) {
		return map[string]int64{"sync_thread": 0}, nil
	}); err != nil {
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
		seen[strings.TrimSuffix(match[1], "_bucket")] = true
		for pair := range strings.SplitSeq(match[2], ",") {
			name, _, _ := strings.Cut(pair, "=")
			if name != "" && !allowedLabels[name] {
				t.Errorf("%s has the label %q, which is not on the list of labels that cannot name anyone", match[1], name)
			}
		}
	}
	// Every lore metric the chart's dashboard and alerts use is one this
	// registry exports, or one the budget workflow publishes through the
	// Temporal SDK (workflows.MetricBudget*).
	fromWorkflows := map[string]bool{"lore_budget_limit": true, "lore_budget_remaining": true, "lore_budget_open_leases": true}
	for _, file := range []string{"../../charts/lore/dashboards/lore.json", "../../charts/lore/templates/prometheusrule.yaml"} {
		b, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		for _, name := range usedRE.FindAllString(string(b), -1) {
			if !seen[name] && !fromWorkflows[name] {
				t.Errorf("%s uses %s, which nothing exports", file, name)
			}
		}
	}
}

var usedRE = regexp.MustCompile(`lore_[a-z_]+`)
