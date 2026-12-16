package dispatch

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"time"

	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"

	"github.com/donaldgifford/lore/internal/observability"
	"github.com/donaldgifford/lore/internal/store"
	"github.com/donaldgifford/lore/internal/workflows"
)

const (
	// DefaultPoll is how often the Dispatcher looks at the outbox when
	// nobody wakes it. A Wake after each commit is the fast path; the
	// poll covers a row another process wrote.
	DefaultPoll = time.Second
	// batch is how many rows one claim takes.
	batch = 100
)

// Outbox is the part of the store the Dispatcher drains.
type Outbox interface {
	DrainOutbox(ctx context.Context, batch int, send func(context.Context, *store.OutboxRow) error) (int, error)
	OpenThreadsByHead(ctx context.Context, repoID int64, sha string) ([]int, error)
	// IndexWaiting reports whether index rows wait for IndexBatch.
	IndexWaiting(ctx context.Context) (bool, error)
}

// Work is what a Dispatcher turns outbox rows into. *Starter implements
// it.
type Work interface {
	SyncThread(ctx context.Context, ref store.ThreadRef, hint *workflows.Hint) error
	Reconcile(ctx context.Context, installationID int64) error
	// IndexBatch starts the one IndexBatch, if it is not running.
	IndexBatch(ctx context.Context) error
}

// Dispatcher drains the outbox into Temporal.
type Dispatcher struct {
	outbox Outbox
	work   Work
	log    *slog.Logger
	poll   time.Duration
	wake   chan struct{}
}

// NewDispatcher returns a Dispatcher over outbox. poll is DefaultPoll
// when zero.
func NewDispatcher(outbox Outbox, work Work, log *slog.Logger, poll time.Duration) *Dispatcher {
	if poll <= 0 {
		poll = DefaultPoll
	}
	if log == nil {
		log = slog.Default()
	}
	return &Dispatcher{outbox: outbox, work: work, log: log, poll: poll, wake: make(chan struct{}, 1)}
}

// Wake asks for a drain now, not at the next poll. It never blocks.
func (d *Dispatcher) Wake() {
	select {
	case d.wake <- struct{}{}:
	default:
	}
}

// Run drains the outbox until ctx ends.
func (d *Dispatcher) Run(ctx context.Context) error {
	tick := time.NewTicker(d.poll)
	defer tick.Stop()
	for {
		d.Drain(ctx)
		select {
		case <-ctx.Done():
			return nil
		case <-d.wake:
		case <-tick.C:
		}
	}
}

// Drain hands on everything that is waiting now. An item that could not
// be handed on stays in the outbox and is offered again later; an error
// claiming is logged and left to the next drain. Index rows are not
// handed on one by one: while any wait, the one IndexBatch is started,
// and it claims them itself (IMPL-0002 question 5).
func (d *Dispatcher) Drain(ctx context.Context) {
	d.drain(ctx)
	d.index(ctx)
}

// index starts IndexBatch while index rows wait. Starting it when it
// runs already does nothing.
func (d *Dispatcher) index(ctx context.Context) {
	waiting, err := d.outbox.IndexWaiting(ctx)
	if err != nil || !waiting {
		if err != nil && ctx.Err() == nil {
			d.log.ErrorContext(ctx, "look for index rows", observability.FieldError, err)
		}
		return
	}
	if err := d.work.IndexBatch(ctx); err != nil && ctx.Err() == nil {
		d.log.WarnContext(ctx, "index batch not started", observability.FieldError, err)
	}
}

func (d *Dispatcher) drain(ctx context.Context) {
	for ctx.Err() == nil {
		n, err := d.outbox.DrainOutbox(ctx, batch, d.send)
		if err != nil {
			if ctx.Err() == nil {
				d.log.ErrorContext(ctx, "drain outbox", observability.FieldError, err)
			}
			return
		}
		if n < batch {
			return
		}
	}
}

// send turns one row into its Temporal call, inside a span that continues
// the trace the row was queued in.
func (d *Dispatcher) send(ctx context.Context, row *store.OutboxRow) error {
	ctx, span := observability.Tracer().Start(observability.ContextWithParent(ctx, row.Traceparent),
		"dispatch "+string(row.Kind), trace.WithSpanKind(trace.SpanKindProducer))
	defer span.End()
	err := d.dispatch(ctx, row)
	if err != nil {
		span.SetStatus(codes.Error, "not handed on")
	}
	if err != nil {
		d.log.WarnContext(ctx, "outbox item not handed on",
			"kind", string(row.Kind), "key", row.DedupeKey, "attempts", row.Attempts, observability.FieldError, err)
	}
	return err
}

func (d *Dispatcher) dispatch(ctx context.Context, row *store.OutboxRow) error {
	hint := workflows.Hint{Class: workflows.ClassLive, At: row.CreatedAt, Traceparent: row.Traceparent}
	if id := row.DeliveryID(); id != "" {
		hint.DeliveryID, hint.Deliveries = id, 1
	}
	switch row.Kind {
	case store.OutboxSyncThread:
		var ref store.ThreadRef
		if err := decode(row, &ref); err != nil {
			return err
		}
		hint.Issue = ref.Kind == store.ThreadIssue
		return d.work.SyncThread(ctx, ref, &hint)
	case store.OutboxSyncHead:
		var ref store.HeadRef
		if err := decode(row, &ref); err != nil {
			return err
		}
		return d.syncHead(ctx, &ref, &hint)
	case store.OutboxReconcileInstallation:
		var ref store.InstallationRef
		if err := decode(row, &ref); err != nil {
			return err
		}
		return d.work.Reconcile(ctx, ref.InstallationID)
	default:
		return fmt.Errorf("outbox item %d: unknown kind %q", row.ID, row.Kind)
	}
}

// syncHead hints every open thread whose head is the commit: a commit
// status names the commit and not the pull requests it belongs to.
func (d *Dispatcher) syncHead(ctx context.Context, ref *store.HeadRef, hint *workflows.Hint) error {
	numbers, err := d.outbox.OpenThreadsByHead(ctx, ref.RepoID, ref.SHA)
	if err != nil {
		return err
	}
	for _, n := range numbers {
		thread := store.ThreadRef{
			InstallationID: ref.InstallationID, RepoID: ref.RepoID, Owner: ref.Owner, Repo: ref.Repo, Number: n,
		}
		if err := d.work.SyncThread(ctx, thread, hint); err != nil {
			return err
		}
	}
	return nil
}

func decode(row *store.OutboxRow, v any) error {
	if err := json.Unmarshal(row.Payload, v); err != nil {
		return fmt.Errorf("outbox item %d: decode %s payload: %w", row.ID, row.Kind, err)
	}
	return nil
}
