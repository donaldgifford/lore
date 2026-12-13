package fakegithub

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strconv"
	"testing"
	"time"
)

// Delivery is one webhook delivery attempt the fake made, as GitHub's
// /app/hook/deliveries reports it.
type Delivery struct {
	// ID is GitHub's per-attempt id; the list's cursor is one.
	ID int64
	// GUID is X-GitHub-Delivery, kept across redeliveries.
	GUID        string
	DeliveredAt time.Time
	Redelivery  bool
	// StatusCode is the receiver's answer; 0 when it never answered.
	StatusCode     int
	Event, Action  string
	InstallationID int64
	RepositoryID   int64
	// AppID is the App the delivery was sent as.
	AppID int64
}

// sentDelivery is a delivery with the body a redelivery sends again.
type sentDelivery struct {
	Delivery
	body []byte
}

// deliverTimeout is how long GitHub waits for a webhook answer.
const deliverTimeout = 10 * time.Second

// Headers of a delivery.
const (
	headerEvent     = "X-GitHub-Event"
	headerDelivery  = "X-GitHub-Delivery"
	headerSignature = "X-Hub-Signature-256"
	headerTargetID  = "X-GitHub-Hook-Installation-Target-ID"
	// headerTargetType is "integration" for an App's webhook.
	headerTargetType = "X-GitHub-Hook-Installation-Target-Type"
	hookUserAgent    = "GitHub-Hookshot/fake"
)

// DeliverOption adjusts one Deliver call.
type DeliverOption func(*deliverOptions)

type deliverOptions struct {
	guid   string
	secret *string
	app    int64
}

// WithGUID sends the delivery with a given X-GitHub-Delivery, as a
// redelivery does.
func WithGUID(guid string) DeliverOption { return func(o *deliverOptions) { o.guid = guid } }

// WithSecret signs with secret instead of the configured webhook secret.
func WithSecret(secret string) DeliverOption { return func(o *deliverOptions) { o.secret = &secret } }

// SetWebhookSecret sets the secret the default App's deliveries are
// signed with.
func (s *Server) SetWebhookSecret(secret string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.webhookSecret = secret
}

// SetWebhookURL sets where a redelivery
// (POST /app/hook/deliveries/{id}/attempts) sends the delivery again: the
// webhook URL of the App's settings.
func (s *Server) SetWebhookURL(url string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.webhookURL = url
}

// Sign is GitHub's X-Hub-Signature-256 for body under secret.
func Sign(secret string, body []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}

// Deliver POSTs payload to url as GitHub delivers event: JSON, signed
// with the webhook secret, with GitHub's headers. It records the answer
// for /app/hook/deliveries and returns the delivery; a connection
// failure is recorded with StatusCode 0.
func (s *Server) Deliver(tb testing.TB, url, event string, payload any, opts ...DeliverOption) Delivery {
	tb.Helper()
	body, o := s.prepare(tb, event, payload, opts)
	ctx, cancel := context.WithTimeout(tb.Context(), deliverTimeout)
	defer cancel()
	req, err := deliveryRequest(ctx, url, event, o, body)
	if err != nil {
		tb.Fatal(err)
	}
	return s.record(event, body, o.guid, o.app, s.answer(req))
}

// RecordUndelivered records a delivery of payload that GitHub sent and
// the receiver never got: no answer, so StatusCode 0. Nothing is sent. A
// redelivery of it sends payload to the webhook URL.
func (s *Server) RecordUndelivered(tb testing.TB, event string, payload any, opts ...DeliverOption) Delivery {
	tb.Helper()
	body, o := s.prepare(tb, event, payload, opts)
	return s.record(event, body, o.guid, o.app, 0)
}

// prepare marshals a payload and resolves a delivery's options: the App
// it is sent as, the secret it is signed with and its GUID.
func (s *Server) prepare(tb testing.TB, event string, payload any, opts []DeliverOption) ([]byte, *deliverOptions) {
	tb.Helper()
	body, o, err := s.prepared(event, payload, opts)
	if err != nil {
		tb.Fatal(err)
	}
	return body, o
}

// prepared is the body of a delivery and what it is sent with.
func (s *Server) prepared(event string, payload any, opts []DeliverOption) ([]byte, *deliverOptions, error) {
	o := &deliverOptions{}
	for _, opt := range opts {
		opt(o)
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, nil, fmt.Errorf("fakegithub: marshal %s payload: %w", event, err)
	}
	s.mu.Lock()
	secret, appID := s.appSecretLocked(o.app)
	s.mu.Unlock()
	o.app = appID
	if o.secret == nil {
		o.secret = &secret
	}
	if o.guid == "" {
		if o.guid, err = newGUID(); err != nil {
			return nil, nil, err
		}
	}
	return body, o, nil
}

// Send is Deliver for a caller that is not a test, the standalone fake
// (cmd/fakegithub): it delivers payload as an event to the webhook URL
// (see SetWebhookURL) and records the attempt.
func (s *Server) Send(ctx context.Context, event string, payload any, opts ...DeliverOption) (Delivery, error) {
	s.mu.Lock()
	url := s.webhookURL
	s.mu.Unlock()
	if url == "" {
		return Delivery{}, errors.New("fakegithub: Send needs SetWebhookURL")
	}
	body, o, err := s.prepared(event, payload, opts)
	if err != nil {
		return Delivery{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, deliverTimeout)
	defer cancel()
	req, err := deliveryRequest(ctx, url, event, o, body)
	if err != nil {
		return Delivery{}, err
	}
	return s.record(event, body, o.guid, o.app, s.answer(req)), nil
}

// deliveryRequest is the POST GitHub makes for one delivery. o is
// resolved: its App, secret and GUID are set.
func deliveryRequest(ctx context.Context, url, event string, o *deliverOptions, body []byte) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("fakegithub: %s delivery request: %w", event, err)
	}
	for name, value := range deliveryHeaders(event, o.guid, o.app) {
		req.Header.Set(name, value)
	}
	req.Header.Set(headerSignature, Sign(*o.secret, body))
	return req, nil
}

// deliveryHeaders are a delivery's headers, less its signature.
func deliveryHeaders(event, guid string, appID int64) map[string]string {
	return map[string]string{
		"Content-Type":   "application/json",
		"User-Agent":     hookUserAgent,
		headerEvent:      event,
		headerDelivery:   guid,
		headerTargetID:   strconv.FormatInt(appID, 10),
		headerTargetType: "integration",
	}
}

// answer sends req and returns the receiver's status code, 0 when it
// never answered in full.
func (s *Server) answer(req *http.Request) int {
	resp, err := s.client.Do(req)
	if err != nil {
		return 0
	}
	defer resp.Body.Close()
	if _, err := io.Copy(io.Discard, resp.Body); err != nil {
		return 0
	}
	return resp.StatusCode
}

// Deliveries returns the recorded delivery attempts of every App, oldest
// first.
func (s *Server) Deliveries() []Delivery {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Delivery, 0, len(s.deliveries))
	for i := range s.deliveries {
		out = append(out, s.deliveries[i].Delivery)
	}
	return out
}

// deliveryFields are the payload fields the deliveries list reports.
type deliveryFields struct {
	Action       string `json:"action"`
	Installation struct {
		ID int64 `json:"id"`
	} `json:"installation"`
	Repository struct {
		ID int64 `json:"id"`
	} `json:"repository"`
}

// record appends one attempt; a GUID seen before is a redelivery.
func (s *Server) record(event string, body []byte, guid string, appID int64, status int) Delivery {
	var p deliveryFields
	if err := json.Unmarshal(body, &p); err != nil {
		p = deliveryFields{} // a non-object payload records no fields
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	d := Delivery{
		ID: int64(len(s.deliveries) + 1), GUID: guid, DeliveredAt: time.Now().UTC().Truncate(time.Second),
		Redelivery: slices.ContainsFunc(s.deliveries, func(x sentDelivery) bool { return x.GUID == guid }),
		StatusCode: status, Event: event, Action: p.Action,
		InstallationID: p.Installation.ID, RepositoryID: p.Repository.ID, AppID: appID,
	}
	s.deliveries = append(s.deliveries, sentDelivery{Delivery: d, body: body})
	return d
}

// listDeliveries serves GET /app/hook/deliveries: the App's attempts,
// newest first, per_page at a time, the next page linked by the last id
// as its cursor.
func (s *Server) listDeliveries(w http.ResponseWriter, r *http.Request, appID int64) {
	per := min(queryInt(r, "per_page", defaultPerPage), maxPerPage)
	s.mu.Lock()
	defer s.mu.Unlock()
	all := make([]*sentDelivery, 0, len(s.deliveries))
	for i := len(s.deliveries) - 1; i >= 0; i-- {
		if s.deliveries[i].AppID == appID {
			all = append(all, &s.deliveries[i])
		}
	}
	if c := r.URL.Query().Get("cursor"); c != "" {
		at := slices.IndexFunc(all, func(d *sentDelivery) bool { return strconv.FormatInt(d.ID, 10) == c })
		all = all[at+1:] // an unknown cursor (-1) starts from the newest
	}
	page := all[:min(per, len(all))]
	out := make([]map[string]any, 0, len(page))
	for _, d := range page {
		out = append(out, deliveryJSON(&d.Delivery))
	}
	if len(all) > per {
		w.Header().Set("Link", fmt.Sprintf(`<%s%s?per_page=%d&cursor=%d>; rel="next"`,
			s.origin(r), r.URL.Path, per, page[len(page)-1].ID))
	}
	writeJSON(w, http.StatusOK, out)
}

func deliveryJSON(d *Delivery) map[string]any {
	status := "OK"
	if d.StatusCode == 0 {
		status = "Invalid HTTP Response: EOF"
	} else if d.StatusCode >= http.StatusMultipleChoices {
		status = "Invalid HTTP Response: " + strconv.Itoa(d.StatusCode)
	}
	return map[string]any{
		"id": d.ID, "guid": d.GUID, "delivered_at": formatTime(d.DeliveredAt),
		"redelivery": d.Redelivery, "duration": 0.1, keyStatus: status, "status_code": d.StatusCode,
		"event": d.Event, keyAction: d.Action, "installation_id": d.InstallationID, "repository_id": d.RepositoryID,
	}
}

// deliveryLocked is the App's delivery attempt with id, or nil. s.mu is
// held.
func (s *Server) deliveryLocked(appID int64, id string) *sentDelivery {
	n, err := strconv.ParseInt(id, 10, 64)
	if err != nil {
		return nil
	}
	for i := range s.deliveries {
		if d := &s.deliveries[i]; d.ID == n && d.AppID == appID {
			return d
		}
	}
	return nil
}

// getDelivery serves GET /app/hook/deliveries/{id}: the attempt with the
// request GitHub made.
func (s *Server) getDelivery(w http.ResponseWriter, appID int64, id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	d := s.deliveryLocked(appID, id)
	if d == nil {
		notFound(w)
		return
	}
	out := deliveryJSON(&d.Delivery)
	out["request"] = map[string]any{
		"headers": deliveryHeaders(d.Event, d.GUID, d.AppID),
		"payload": json.RawMessage(d.body),
	}
	out["response"] = map[string]any{"headers": map[string]string{}, "payload": nil}
	writeJSON(w, http.StatusOK, out)
}

// redeliver serves POST /app/hook/deliveries/{id}/attempts: it sends the
// attempt again, with its GUID and body and a fresh signature, to the
// webhook URL, records the new attempt and answers 202. Unlike GitHub it
// has sent the redelivery before it answers, so a test need not wait.
func (s *Server) redeliver(w http.ResponseWriter, r *http.Request, appID int64, id string) {
	s.mu.Lock()
	var d sentDelivery
	found := s.deliveryLocked(appID, id)
	if found != nil {
		d = *found
	}
	url := s.webhookURL
	secret, _ := s.appSecretLocked(appID)
	s.mu.Unlock()
	if found == nil {
		notFound(w)
		return
	}
	if url == "" {
		writeJSON(w, http.StatusInternalServerError, message("fakegithub: a redelivery needs SetWebhookURL"))
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), deliverTimeout)
	defer cancel()
	req, err := deliveryRequest(ctx, url, d.Event, &deliverOptions{guid: d.GUID, secret: &secret, app: appID}, d.body)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, message(err.Error()))
		return
	}
	s.record(d.Event, d.body, d.GUID, appID, s.answer(req))
	writeJSON(w, http.StatusAccepted, map[string]any{})
}

// newGUID is a random version-4 UUID, as X-GitHub-Delivery carries.
func newGUID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", fmt.Errorf("fakegithub: delivery id: %w", err)
	}
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:]), nil
}
