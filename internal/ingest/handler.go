package ingest

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"time"

	"github.com/donaldgifford/lore/internal/config"
	"github.com/donaldgifford/lore/internal/observability"
	"github.com/donaldgifford/lore/internal/store"
)

// Path is where the webhook is served.
const Path = "/webhooks/github"

// MaxBody is the largest delivery ingest reads, GitHub's payload cap.
const MaxBody = 25 << 20

// DefaultDeadline bounds recording a delivery, inside the 10 seconds
// GitHub waits for an answer.
const DefaultDeadline = 8 * time.Second

// Outcomes of a delivery, the outcome label of the webhook metric.
const (
	// OutcomeApplied: recorded, with events or work to hand on.
	OutcomeApplied = "applied"
	// OutcomeIgnored: recorded, and lore had no use for it.
	OutcomeIgnored = "ignored"
	// OutcomeDuplicate: a delivery already recorded.
	OutcomeDuplicate = "duplicate"
	// OutcomeInvalid: verified, but not what its event name promised.
	// It is recorded as failed and answered 202: GitHub sending it again
	// would not help.
	OutcomeInvalid = "invalid"
	// OutcomeRejected: not a delivery lore can check: the wrong method,
	// no delivery id, an app it does not know. Nothing is recorded.
	OutcomeRejected = "rejected"
	// OutcomeUnverified: the signature did not check. Nothing is
	// recorded. This is the one to alert on: a wrong secret, or someone
	// who is not GitHub.
	OutcomeUnverified = "unverified"
	// OutcomeFailed: the store refused it. Answered 503 so GitHub marks
	// the delivery failed and repair asks for it again.
	OutcomeFailed = "failed"
)

// Store is the part of the store ingest writes through.
type Store interface {
	AppendDelivery(ctx context.Context, d *store.Delivery, events ...store.Event) (store.DeliveryResult, error)
}

// Metrics is what ingest records. observability.Metrics implements it.
type Metrics interface {
	// Webhook counts one delivery by app, event and outcome.
	Webhook(app, event, outcome string)
	// WebhookApplied records how long a delivery took from arrival to
	// commit.
	WebhookApplied(d time.Duration)
}

type nopMetrics struct{}

func (nopMetrics) Webhook(string, string, string) {}
func (nopMetrics) WebhookApplied(time.Duration)   {}

// Options configure a Handler.
type Options struct {
	Config  *config.Config
	Secrets Secrets
	Store   Store
	// Metrics may be nil.
	Metrics Metrics
	Logger  *slog.Logger
	// Deadline bounds recording a delivery; DefaultDeadline when zero.
	Deadline time.Duration
	// Now is the clock; time.Now when nil.
	Now func() time.Time
	// Wake, when not nil, is called after a delivery with work for the
	// outbox commits, so the dispatcher does not wait for its next poll.
	Wake func()
}

// Handler is the webhook endpoint.
type Handler struct {
	cfg        *config.Config
	secrets    Secrets
	store      Store
	translator *Translator
	metrics    Metrics
	log        *slog.Logger
	deadline   time.Duration
	now        func() time.Time
	wake       func()
}

// NewHandler builds the handler from opts.
func NewHandler(opts *Options) *Handler {
	h := &Handler{
		cfg:        opts.Config,
		secrets:    opts.Secrets,
		store:      opts.Store,
		translator: NewTranslator(opts.Config),
		metrics:    opts.Metrics,
		log:        opts.Logger,
		deadline:   opts.Deadline,
		now:        opts.Now,
		wake:       opts.Wake,
	}
	if h.log == nil {
		h.log = slog.Default()
	}
	if h.metrics == nil {
		h.metrics = nopMetrics{}
	}
	if h.deadline <= 0 {
		h.deadline = DefaultDeadline
	}
	if h.now == nil {
		h.now = time.Now
	}
	if h.wake == nil {
		h.wake = func() {}
	}
	return h
}

// ServeHTTP answers one delivery.
func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	meta := Meta{
		GUID:       r.Header.Get(HeaderDelivery),
		Event:      r.Header.Get(HeaderEvent),
		ReceivedAt: h.now(),
	}
	var got translated
	status, outcome := h.serve(w, r, &meta, &got)
	w.WriteHeader(status)
	h.metrics.Webhook(meta.App, metricEvent(meta.Event), outcome)
	h.logDelivery(r.Context(), &meta, &got, outcome, status)
}

// translated is what the delivery line reports of a translation.
type translated struct {
	action         string
	installationID int64
	repoID         int64
}

// logDelivery writes the one line every answered delivery leaves, rejected
// ones included: which delivery it was, what lore made of it, and how
// long that took. Searching the logs by delivery id always finds it.
func (h *Handler) logDelivery(ctx context.Context, meta *Meta, got *translated, outcome string, status int) {
	h.log.InfoContext(ctx, "delivery",
		observability.FieldDeliveryID, observability.LogSafe(meta.GUID),
		observability.FieldEvent, observability.LogSafe(metricEvent(meta.Event)),
		observability.FieldAction, observability.LogSafe(got.action),
		observability.FieldApp, meta.App,
		observability.FieldInstallationID, got.installationID,
		observability.FieldRepoID, got.repoID,
		observability.FieldOutcome, outcome,
		observability.FieldStatus, status,
		observability.FieldDurationMS, h.now().Sub(meta.ReceivedAt).Milliseconds(),
	)
}

// metricEvent keeps the event label to names lore knows, so a caller
// cannot mint metric series by inventing event names.
func metricEvent(event string) string {
	if _, ok := handlers[event]; ok || event == eventPing {
		return event
	}
	return "other"
}

const eventPing = "ping"

// serve decides the answer and the outcome.
func (h *Handler) serve(w http.ResponseWriter, r *http.Request, meta *Meta, got *translated) (status int, outcome string) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		return http.StatusMethodNotAllowed, OutcomeRejected
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, MaxBody))
	if err != nil {
		if tooLarge := new(http.MaxBytesError); errors.As(err, &tooLarge) {
			return http.StatusRequestEntityTooLarge, OutcomeRejected
		}
		return http.StatusBadRequest, OutcomeRejected
	}
	app, err := appFor(h.cfg, r.Header.Get(HeaderTargetID))
	if err != nil || meta.GUID == "" || meta.Event == "" {
		return http.StatusBadRequest, OutcomeRejected
	}
	meta.App = app.Name
	payload, err := verify(h.secrets[app.Name], r.Header.Get(HeaderSignature), r.Header.Get("Content-Type"), body)
	if err != nil {
		h.log.WarnContext(r.Context(), "rejected delivery",
			observability.FieldDeliveryID, observability.LogSafe(meta.GUID), observability.FieldApp, app.Name,
			observability.FieldEvent, observability.LogSafe(meta.Event), observability.FieldError, err)
		return http.StatusUnauthorized, OutcomeUnverified
	}
	if meta.Event == eventPing {
		return http.StatusOK, OutcomeIgnored
	}
	return h.record(r.Context(), meta, payload, got)
}

// record translates a verified delivery and writes it down.
func (h *Handler) record(ctx context.Context, meta *Meta, payload []byte, got *translated) (status int, outcome string) {
	// GitHub hanging up must not cut the write short; the deadline does.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), h.deadline)
	defer cancel()

	tr, terr := h.translator.Translate(meta, payload)
	*got = translated{action: tr.Action, installationID: tr.InstallationID, repoID: tr.RepoID}
	d := store.Delivery{
		GUID:           meta.GUID,
		Event:          meta.Event,
		Action:         tr.Action,
		App:            meta.App,
		InstallationID: tr.InstallationID,
		RepoID:         tr.RepoID,
		ReceivedAt:     meta.ReceivedAt,
		Payload:        payload,
		Outbox:         tr.Outbox,
		Access:         tr.Access,
	}
	events := tr.Events
	if terr != nil {
		// What could be read of it is kept with the error, and nothing of
		// it is applied.
		h.log.WarnContext(
			ctx,
			"delivery not understood",
			observability.FieldDeliveryID,
			observability.LogSafe(meta.GUID),
			observability.FieldEvent,
			observability.LogSafe(meta.Event),
			observability.FieldError,
			observability.LogSafe(terr.Error()),
		)
		d.Error, d.Outbox, events = terr.Error(), nil, nil
		// d.Access stands: it errs towards reading a listing again, and
		// a revocation must not wait on the rest of the payload.
	}

	res, err := h.store.AppendDelivery(ctx, &d, events...)
	switch {
	case err != nil:
		h.log.ErrorContext(
			ctx,
			"record delivery",
			observability.FieldDeliveryID,
			observability.LogSafe(meta.GUID),
			observability.FieldEvent,
			observability.LogSafe(meta.Event),
			observability.FieldError,
			observability.LogSafe(err.Error()),
		)
		return http.StatusServiceUnavailable, OutcomeFailed
	case res.Duplicate:
		return http.StatusAccepted, OutcomeDuplicate
	case terr != nil:
		return http.StatusAccepted, OutcomeInvalid
	case len(events) == 0 && len(d.Outbox) == 0 && d.Access.IsZero():
		return http.StatusAccepted, OutcomeIgnored
	}

	h.metrics.WebhookApplied(h.now().Sub(meta.ReceivedAt))
	if hasOutbox(&d, events) {
		h.wake()
	}
	return http.StatusAccepted, OutcomeApplied
}

func hasOutbox(d *store.Delivery, events []store.Event) bool {
	if len(d.Outbox) > 0 {
		return true
	}
	for i := range events {
		if len(events[i].Outbox) > 0 {
			return true
		}
	}
	return false
}
