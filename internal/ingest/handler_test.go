package ingest

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/donaldgifford/lore/internal/config"
	"github.com/donaldgifford/lore/internal/store"
)

const testSecret = "it's a secret to everybody"

// fakeStore records what the handler writes.
type fakeStore struct {
	deliveries []*store.Delivery
	events     [][]store.Event
	seen       map[string]bool
	err        error
}

func (f *fakeStore) AppendDelivery(_ context.Context, d *store.Delivery, events ...store.Event) (store.DeliveryResult, error) {
	if f.err != nil {
		return store.DeliveryResult{}, f.err
	}
	if f.seen[d.GUID] {
		return store.DeliveryResult{Duplicate: true}, nil
	}
	if f.seen == nil {
		f.seen = make(map[string]bool)
	}
	f.seen[d.GUID] = true
	f.deliveries = append(f.deliveries, d)
	f.events = append(f.events, events)
	return store.DeliveryResult{Outcomes: make([]store.Outcome, len(events))}, nil
}

type fakeMetrics struct {
	outcomes []string
}

func (f *fakeMetrics) Webhook(_, _, outcome string) { f.outcomes = append(f.outcomes, outcome) }
func (*fakeMetrics) WebhookApplied(time.Duration)   {}

func sign(secret string, body []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}

type request struct {
	method    string
	event     string
	guid      string
	target    string
	signature string
	body      []byte
}

func (r *request) send(t *testing.T, h http.Handler) int {
	t.Helper()
	method := r.method
	if method == "" {
		method = http.MethodPost
	}
	req := httptest.NewRequestWithContext(t.Context(), method, Path, bytes.NewReader(r.body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(HeaderEvent, r.event)
	req.Header.Set(HeaderDelivery, r.guid)
	req.Header.Set(HeaderTargetID, r.target)
	req.Header.Set(HeaderSignature, r.signature)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec.Code
}

func TestHandler(t *testing.T) {
	opened := payload(action("opened"), pullJSON, repoJSON, installJSON, senderJSON)
	star := payload(action("created"), repoJSON, installJSON, senderJSON)
	broken := payload(action("opened"), repoJSON, installJSON, senderJSON)

	tests := []struct {
		name        string
		req         request
		storeErr    error
		wantStatus  int
		wantOutcome string
		// wantRecorded is how many deliveries reach the store.
		wantRecorded int
		wantEvents   int
		wantWake     bool
	}{
		{
			name:       "a pull request event is applied",
			req:        request{event: "pull_request", guid: "g1", target: "42", signature: sign(testSecret, opened), body: opened},
			wantStatus: http.StatusAccepted, wantOutcome: OutcomeApplied, wantRecorded: 1, wantEvents: 1, wantWake: true,
		},
		{
			name:       "an event lore does not take is recorded and ignored",
			req:        request{event: "star", guid: "g1", target: "42", signature: sign(testSecret, star), body: star},
			wantStatus: http.StatusAccepted, wantOutcome: OutcomeIgnored, wantRecorded: 1,
		},
		{
			name:       "a payload that is not what its event promised is recorded as failed",
			req:        request{event: "pull_request", guid: "g1", target: "42", signature: sign(testSecret, broken), body: broken},
			wantStatus: http.StatusAccepted, wantOutcome: OutcomeInvalid, wantRecorded: 1,
		},
		{
			name:       "ping is answered and not recorded",
			req:        request{event: "ping", guid: "g1", target: "42", signature: sign(testSecret, star), body: star},
			wantStatus: http.StatusOK, wantOutcome: OutcomeIgnored,
		},
		{
			name:       "a wrong signature",
			req:        request{event: "pull_request", guid: "g1", target: "42", signature: sign("guess", opened), body: opened},
			wantStatus: http.StatusUnauthorized, wantOutcome: OutcomeUnverified,
		},
		{
			name:       "no signature",
			req:        request{event: "pull_request", guid: "g1", target: "42", body: opened},
			wantStatus: http.StatusUnauthorized, wantOutcome: OutcomeUnverified,
		},
		{
			name: "a SHA-1 signature",
			req: request{
				event: "pull_request", guid: "g1", target: "42", body: opened,
				signature: "sha1=0000000000000000000000000000000000000000",
			},
			wantStatus: http.StatusUnauthorized, wantOutcome: OutcomeUnverified,
		},
		{
			name:       "another app",
			req:        request{event: "pull_request", guid: "g1", target: "7", signature: sign(testSecret, opened), body: opened},
			wantStatus: http.StatusBadRequest, wantOutcome: OutcomeRejected,
		},
		{
			name:       "no delivery id",
			req:        request{event: "pull_request", target: "42", signature: sign(testSecret, opened), body: opened},
			wantStatus: http.StatusBadRequest, wantOutcome: OutcomeRejected,
		},
		{
			name:       "not a POST",
			req:        request{method: http.MethodGet, event: "pull_request", guid: "g1", target: "42"},
			wantStatus: http.StatusMethodNotAllowed, wantOutcome: OutcomeRejected,
		},
		{
			name:       "the store is down",
			req:        request{event: "pull_request", guid: "g1", target: "42", signature: sign(testSecret, opened), body: opened},
			storeErr:   errors.New("connection refused"),
			wantStatus: http.StatusServiceUnavailable, wantOutcome: OutcomeFailed,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			st := &fakeStore{err: tt.storeErr}
			metrics := &fakeMetrics{}
			woken := false
			h := NewHandler(&Options{
				Config:  testCfg(t),
				Secrets: Secrets{"home": config.NewSecret([]byte(testSecret))},
				Store:   st,
				Metrics: metrics,
				Wake:    func() { woken = true },
			})

			if got := tt.req.send(t, h); got != tt.wantStatus {
				t.Errorf("status = %d, want %d", got, tt.wantStatus)
			}
			if len(metrics.outcomes) != 1 || metrics.outcomes[0] != tt.wantOutcome {
				t.Errorf("outcome = %v, want [%s]", metrics.outcomes, tt.wantOutcome)
			}
			if len(st.deliveries) != tt.wantRecorded {
				t.Fatalf("deliveries recorded = %d, want %d", len(st.deliveries), tt.wantRecorded)
			}
			if tt.wantRecorded == 1 {
				if got := len(st.events[0]); got != tt.wantEvents {
					t.Errorf("events recorded = %d, want %d", got, tt.wantEvents)
				}
				if failed := st.deliveries[0].Error != ""; failed != (tt.wantOutcome == OutcomeInvalid) {
					t.Errorf("delivery error = %q, want set only for an invalid payload", st.deliveries[0].Error)
				}
			}
			if woken != tt.wantWake {
				t.Errorf("dispatcher woken = %t, want %t", woken, tt.wantWake)
			}
		})
	}
}

func TestHandlerDuplicate(t *testing.T) {
	opened := payload(action("opened"), pullJSON, repoJSON, installJSON, senderJSON)
	st := &fakeStore{}
	metrics := &fakeMetrics{}
	h := NewHandler(&Options{
		Config:  testCfg(t),
		Secrets: Secrets{"home": config.NewSecret([]byte(testSecret))},
		Store:   st,
		Metrics: metrics,
	})
	req := request{event: "pull_request", guid: "g1", target: "42", signature: sign(testSecret, opened), body: opened}

	for i, want := range []string{OutcomeApplied, OutcomeDuplicate} {
		if got := req.send(t, h); got != http.StatusAccepted {
			t.Errorf("delivery %d: status = %d, want 202", i+1, got)
		}
		if metrics.outcomes[i] != want {
			t.Errorf("delivery %d: outcome = %s, want %s", i+1, metrics.outcomes[i], want)
		}
	}
	if len(st.deliveries) != 1 {
		t.Errorf("deliveries recorded = %d, want 1", len(st.deliveries))
	}
}

func TestHandlerLogsEveryDelivery(t *testing.T) {
	opened := payload(action("opened"), pullJSON, repoJSON, installJSON, senderJSON)
	tests := []struct {
		name        string
		req         request
		wantOutcome string
		wantRepo    bool
	}{
		{
			name:        "an applied delivery",
			req:         request{event: "pull_request", guid: "g-applied", target: "42", signature: sign(testSecret, opened), body: opened},
			wantOutcome: OutcomeApplied, wantRepo: true,
		},
		{
			name:        "an unverified delivery",
			req:         request{event: "pull_request", guid: "g-unverified", target: "42", signature: sign("guess", opened), body: opened},
			wantOutcome: OutcomeUnverified,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var buf bytes.Buffer
			h := NewHandler(&Options{
				Config:  testCfg(t),
				Secrets: Secrets{"home": config.NewSecret([]byte(testSecret))},
				Store:   &fakeStore{},
				Logger:  slog.New(slog.NewJSONHandler(&buf, nil)),
			})
			tt.req.send(t, h)

			var line map[string]any
			for l := range bytes.Lines(buf.Bytes()) {
				var m map[string]any
				if err := json.Unmarshal(l, &m); err != nil {
					t.Fatalf("log line %q: %v", l, err)
				}
				if m["msg"] == "delivery" {
					line = m
				}
			}
			if line == nil {
				t.Fatalf("no delivery line in %s", buf.String())
			}
			if line["level"] != "INFO" || line["delivery_id"] != tt.req.guid ||
				line["event"] != "pull_request" || line["outcome"] != tt.wantOutcome {
				t.Errorf("delivery line = %v", line)
			}
			if _, ok := line["duration_ms"]; !ok {
				t.Errorf("delivery line has no duration: %v", line)
			}
			if gotRepo := line["repo_id"] != float64(0); gotRepo != tt.wantRepo {
				t.Errorf("repo_id = %v, want set %t", line["repo_id"], tt.wantRepo)
			}
		})
	}
}
