package store

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/donaldgifford/lore/internal/observability"
	"github.com/donaldgifford/lore/internal/store/db"
)

// Writer records events and applies them to the projections. Its pool
// logs in as lore_writer, the role of ingest and the worker.
type Writer struct {
	pool         *pgxpool.Pool
	metadataOnly bool
	index        bool
}

// WriterOption changes how a Writer records.
type WriterOption func(*Writer)

// WithMetadataOnly makes the Writer drop what people wrote before it
// records anything (sync.comment_bodies = false): the bodies of pull
// requests, comments and reviews, the diff hunks of review comments, and
// the payloads GitHub sent. They reach neither the projections nor the
// log, so nothing can bring them back.
func WithMetadataOnly() WriterOption {
	return func(w *Writer) { w.metadataOnly = true }
}

// WithIndex makes the Writer queue an OutboxIndex row, in the event's
// own transaction, for every applied event that changes what a search
// document is built from. Without a search block nothing would ever take
// those rows, so a role sets it only with one; turning search on starts
// with a full build, so nothing is missed.
func WithIndex() WriterOption {
	return func(w *Writer) { w.index = true }
}

// NewWriter returns a Writer on pool.
func NewWriter(pool *pgxpool.Pool, opts ...WriterOption) *Writer {
	w := &Writer{pool: pool}
	for _, opt := range opts {
		opt(w)
	}
	return w
}

// redact drops what a person wrote from a mutation.
func redact(m Mutation) {
	switch m := m.(type) {
	case *ThreadSynced:
		m.Body = ""
	case *ThreadHinted:
		m.Body = ""
	case *EntryUpserted:
		m.Entry.Body, m.Entry.DiffHunk = "", ""
	case *Noted:
		m.Payload = nil
	}
}

// DeliveryResult is what AppendDelivery did.
type DeliveryResult struct {
	// Duplicate is true when the delivery's GUID was already recorded.
	// Nothing was written.
	Duplicate bool
	// Outcomes has one entry per event, in order.
	Outcomes []Outcome
}

// AppendAndApply records events and applies each to the projections in
// one transaction, with any outbox rows. It returns what was done with
// each event, in order.
//
// An event whose Key is already recorded is skipped, so a caller may
// retry freely. Either every event commits or none does. The sets of a
// ThreadSynced are sorted in place.
func (w *Writer) AppendAndApply(ctx context.Context, events ...Event) ([]Outcome, error) {
	if len(events) == 0 {
		return nil, nil
	}
	res, err := w.append(ctx, nil, events)
	if err != nil {
		return nil, err
	}
	return res.Outcomes, nil
}

// AppendDelivery records a webhook delivery and the events it produced
// in one transaction. A delivery whose GUID is already recorded is
// skipped whole. A delivery with no events is recorded as ignored, or as
// failed when d.Error is set.
func (w *Writer) AppendDelivery(ctx context.Context, d *Delivery, events ...Event) (DeliveryResult, error) {
	if err := d.validate(); err != nil {
		return DeliveryResult{}, err
	}
	return w.append(ctx, d, events)
}

func (w *Writer) append(ctx context.Context, d *Delivery, events []Event) (res DeliveryResult, err error) {
	if err := w.prepare(d, events); err != nil {
		return DeliveryResult{}, err
	}

	tx, err := w.pool.Begin(ctx)
	if err != nil {
		return DeliveryResult{}, fmt.Errorf("begin append: %w", err)
	}
	defer func() {
		if err != nil {
			_ = tx.Rollback(ctx) //nolint:errcheck // the append error is the one to report
		}
	}()

	q := db.New(tx)
	var guid string
	if d != nil {
		guid = d.GUID
		fresh, err := recordDelivery(ctx, q, d, len(events))
		if err != nil {
			return DeliveryResult{}, err
		}
		if !fresh {
			return DeliveryResult{Duplicate: true}, tx.Rollback(ctx)
		}
	}

	if err := lockFor(ctx, tx, events); err != nil {
		return DeliveryResult{}, err
	}

	res.Outcomes = make([]Outcome, len(events))
	for i := range events {
		res.Outcomes[i], err = appendOne(ctx, q, &events[i], guid, w.index)
		if err != nil {
			return DeliveryResult{}, err
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return DeliveryResult{}, fmt.Errorf("commit append: %w", err)
	}
	return res, nil
}

// prepare validates the events and puts them in the form the log keeps.
func (w *Writer) prepare(d *Delivery, events []Event) error {
	for i := range events {
		if err := events[i].validate(); err != nil {
			return err
		}
		// Postgres keeps microseconds. Truncating here makes the time
		// compared now the one a rebuild will read back.
		events[i].ObservedAt = events[i].ObservedAt.UTC().Truncate(time.Microsecond)
		if w.metadataOnly {
			redact(events[i].Mutation)
		}
	}
	if w.metadataOnly && d != nil {
		d.Payload = nil
	}
	return nil
}

// recordDelivery records a delivery and the work it asks for. It reports
// false, having written nothing, for a delivery already recorded.
func recordDelivery(ctx context.Context, q *db.Queries, d *Delivery, events int) (fresh bool, err error) {
	fresh, err = insertDelivery(ctx, q, d, events)
	if err != nil || !fresh {
		return false, err
	}
	for i := range d.Outbox {
		if err := insertOutbox(ctx, q, &d.Outbox[i], d.GUID); err != nil {
			return false, fmt.Errorf("outbox for delivery %s: %w", d.GUID, err)
		}
	}
	if err := applyAccess(ctx, q, d.App, &d.Access); err != nil {
		return false, fmt.Errorf("delivery %s: %w", d.GUID, err)
	}
	return true, nil
}

func insertDelivery(ctx context.Context, q *db.Queries, d *Delivery, events int) (bool, error) {
	status := deliveryApplied
	switch {
	case d.Error != "":
		status = deliveryFailed
	case events == 0 && len(d.Outbox) == 0 && d.Access.IsZero():
		status = deliveryIgnored
	}
	rows, err := q.InsertDelivery(ctx, db.InsertDeliveryParams{
		Guid:           d.GUID,
		Event:          d.Event,
		Action:         d.Action,
		App:            d.App,
		InstallationID: nullInt64(d.InstallationID),
		RepoID:         nullInt64(d.RepoID),
		ReceivedAt:     d.ReceivedAt,
		Status:         status,
		Error:          d.Error,
		Payload:        d.Payload,
	})
	if err != nil {
		return false, fmt.Errorf("record delivery %s: %w", d.GUID, err)
	}
	return rows == 1, nil
}

// appendOne records one event and applies it, and with index queues the
// search work it causes.
func appendOne(ctx context.Context, q *db.Queries, e *Event, guid string, index bool) (Outcome, error) {
	payload, digest, err := encode(e.Mutation)
	if err != nil {
		return "", fmt.Errorf("encode %s: %w", e.Key, err)
	}
	repoID, number := e.Mutation.thread()

	if digest != "" {
		same, err := unchanged(ctx, q, repoID, number, digest)
		if err != nil {
			return "", fmt.Errorf("read snapshot digest for %s: %w", e.Key, err)
		}
		if same {
			return OutcomeUnchanged, nil
		}
	}

	id, err := q.InsertEvent(ctx, db.InsertEventParams{
		Key:            e.Key,
		Source:         string(e.Source),
		Kind:           string(e.Mutation.Kind()),
		Version:        payloadVersion,
		Subject:        e.Mutation.subject(),
		InstallationID: nullInt64(e.InstallationID),
		RepoID:         nullInt64(repoID),
		ThreadNumber:   nullInt32(number),
		ActorLogin:     nullText(e.ActorLogin),
		DeliveryGuid:   nullText(guid),
		ObservedAt:     e.ObservedAt,
		Payload:        payload,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return OutcomeDuplicate, nil
	}
	if err != nil {
		return "", fmt.Errorf("record %s: %w", e.Key, err)
	}

	entered, err := entersScope(ctx, q, e.Mutation)
	if err != nil {
		return "", fmt.Errorf("read scope for %s: %w", e.Key, err)
	}
	// Read before applying: a deleted label is gone from its threads
	// after.
	reindex, err := indexRefs(ctx, q, e.Mutation, index)
	if err != nil {
		return "", fmt.Errorf("read what %s changes in the index: %w", e.Key, err)
	}
	a := applier{q: q, id: id, e: e, digest: digest}
	applied, err := a.apply(ctx)
	if err != nil {
		return "", fmt.Errorf("apply %s %s: %w", e.Mutation.Kind(), e.Key, err)
	}
	if !applied {
		reindex = nil
	}

	outcome := OutcomeApplied
	if !applied {
		outcome = OutcomeStale
		if err := q.MarkEventStale(ctx, id); err != nil {
			return "", fmt.Errorf("mark %s stale: %w", e.Key, err)
		}
	}
	if err := aftermath(ctx, q, e.Mutation, id, applied, entered); err != nil {
		return "", fmt.Errorf("after %s %s: %w", e.Mutation.Kind(), e.Key, err)
	}

	if err := queue(ctx, q, e.Outbox, reindex, guid); err != nil {
		return "", fmt.Errorf("outbox for %s: %w", e.Key, err)
	}
	return outcome, nil
}

// queue inserts an event's outbox items and the index rows it causes.
func queue(ctx context.Context, q *db.Queries, items []OutboxItem, reindex []IndexRef, guid string) error {
	for _, ref := range reindex {
		items = append(items, IndexItem(ref))
	}
	for i := range items {
		if err := insertOutbox(ctx, q, &items[i], guid); err != nil {
			return err
		}
	}
	return nil
}

// entersScope reports whether m brings into scope a repository that is
// not in it now: one never seen, one that had left, or one that had been
// removed.
func entersScope(ctx context.Context, q *db.Queries, m Mutation) (bool, error) {
	up, ok := m.(*RepoUpserted)
	if !ok || !up.Repo.InScope {
		return false, nil
	}
	inScope, err := q.GetRepoScopeForUpdate(ctx, up.Repo.ID)
	if errors.Is(err, pgx.ErrNoRows) {
		return true, nil
	}
	return !inScope, err
}

// aftermath keeps the state outside the projections in step with an
// event just applied. A purge removes what the repository left there. A
// repository entering scope loses its backfill state, so the next
// backfill starts from the beginning: nothing was recorded for it while
// it was out. A rebuild runs neither, because none of that state is
// rebuilt.
func aftermath(ctx context.Context, q *db.Queries, m Mutation, eventID int64, applied, entered bool) error {
	switch m := m.(type) {
	case *RepoPurged:
		if applied {
			return forget(ctx, q, m.ID, eventID)
		}
	case *RepoUpserted:
		if entered {
			return q.DeleteRepoSync(ctx, m.Repo.ID)
		}
	}
	return nil
}

// unchanged reports whether digest is that of the snapshot the thread's
// row was last written from.
func unchanged(ctx context.Context, q *db.Queries, repoID int64, number int, digest string) (bool, error) {
	pull, err := q.GetPull(ctx, db.GetPullParams{RepoID: repoID, Number: i32(number)})
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return pull.SnapshotDigest == digest, nil
}

// encode returns the payload to store for m. A complete snapshot also has
// a digest of that payload: reading the same state twice gives the same
// one.
func encode(m Mutation) (payload []byte, digest string, err error) {
	synced, ok := m.(*ThreadSynced)
	if ok {
		synced.normalize()
	}
	payload, err = json.Marshal(m)
	if err != nil {
		return nil, "", err
	}
	if ok {
		sum := sha256.Sum256(payload)
		digest = hex.EncodeToString(sum[:])
	}
	return payload, digest, nil
}

// forget removes what a purged repository leaves outside the
// projections: the payloads of the events that built its threads, and
// what people kept for it. A rebuild does not run it, because none of it
// is rebuilt.
func forget(ctx context.Context, q *db.Queries, repoID, purgeEventID int64) error {
	if _, err := q.TrimRepoEvents(ctx, db.TrimRepoEventsParams{RepoID: &repoID, BeforeID: purgeEventID}); err != nil {
		return fmt.Errorf("trim events: %w", err)
	}
	for _, del := range []func(context.Context, int64) error{
		q.DeleteRepoDrafts, q.DeleteRepoViewedFiles, q.DeleteRepoAccess, q.DeleteRepoSync,
	} {
		if err := del(ctx, repoID); err != nil {
			return err
		}
	}
	return nil
}

// insertOutbox queues item. deliveryID, when not empty, is the delivery
// that asked for it, and travels in the payload as "delivery_id" so the
// work it causes can be found by it in the logs. The trace in ctx is
// stored beside it, for the dispatcher to continue. Rows that collapse
// keep the first delivery's id and trace.
func insertOutbox(ctx context.Context, q *db.Queries, item *OutboxItem, deliveryID string) error {
	payload, err := outboxPayload(item.Payload, deliveryID)
	if err != nil {
		return fmt.Errorf("encode %s: %w", item.Kind, err)
	}
	return q.InsertOutbox(ctx, db.InsertOutboxParams{
		Kind:        string(item.Kind),
		DedupeKey:   item.DedupeKey,
		Payload:     payload,
		Traceparent: nullText(observability.Traceparent(ctx)),
	})
}

// outboxPayload encodes payload, a JSON object, with deliveryID added
// under DeliveryIDField.
func outboxPayload(payload any, deliveryID string) ([]byte, error) {
	b, err := json.Marshal(payload)
	if err != nil || deliveryID == "" {
		return b, err
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(b, &obj); err != nil {
		return nil, fmt.Errorf("payload is not an object: %w", err)
	}
	id, err := json.Marshal(deliveryID)
	if err != nil {
		return nil, err
	}
	obj[DeliveryIDField] = id
	return json.Marshal(obj)
}

// Advisory lock spaces: the first key of every lock lore takes, so they
// cannot meet another user's single-key locks.
const (
	// lockStore is held shared by every append and exclusively by a
	// rebuild.
	lockStore = 0x6c6f7265 // "lore"
	// lockInstallation serializes events about an installation as a
	// whole against events about its repositories.
	lockInstallation = lockStore + 1
	// lockRepo serializes events about one repository.
	lockRepo = lockStore + 2
)

// lockFor takes the locks an append of events needs, for the rest of the
// transaction. Events about one repository are serialized, so the order
// their ids are allocated in is the order they were applied in, which is
// what lets a rebuild replay by id. An event about no repository (an
// installation, a team) excludes every event of its installation.
//
// Locks are taken in one order (store, installations, repositories, each
// ascending), so appends that span several cannot deadlock.
func lockFor(ctx context.Context, tx pgx.Tx, events []Event) error {
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock_shared($1::int, 0)`, lockStore); err != nil {
		return fmt.Errorf("lock store: %w", err)
	}

	exclusive := make(map[int64]bool)
	var repos []int64
	for i := range events {
		repoID, _ := events[i].Mutation.thread()
		inst := events[i].InstallationID
		if repoID == 0 {
			exclusive[inst] = true
			continue
		}
		repos = append(repos, repoID)
		if inst != 0 && !exclusive[inst] {
			exclusive[inst] = false
		}
	}

	insts := make([]int64, 0, len(exclusive))
	for id := range exclusive {
		insts = append(insts, id)
	}
	slices.Sort(insts)
	for _, id := range insts {
		stmt := `SELECT pg_advisory_xact_lock_shared($1::int, hashtext($2::bigint::text))`
		if exclusive[id] {
			stmt = `SELECT pg_advisory_xact_lock($1::int, hashtext($2::bigint::text))`
		}
		if _, err := tx.Exec(ctx, stmt, lockInstallation, id); err != nil {
			return fmt.Errorf("lock installation %d: %w", id, err)
		}
	}

	slices.Sort(repos)
	for _, id := range slices.Compact(repos) {
		if _, err := tx.Exec(ctx,
			`SELECT pg_advisory_xact_lock($1::int, hashtext($2::bigint::text))`, lockRepo, id); err != nil {
			return fmt.Errorf("lock repository %d: %w", id, err)
		}
	}
	return nil
}

func nullInt64(v int64) *int64 {
	if v == 0 {
		return nil
	}
	return &v
}

func nullInt32(v int) *int32 {
	if v == 0 {
		return nil
	}
	n := i32(v)
	return &n
}

func nullText(v string) *string {
	if v == "" {
		return nil
	}
	return &v
}

// i32 narrows a number that fits in a Postgres integer.
func i32(v int) int32 {
	return int32(v) //nolint:gosec // G115: thread numbers, line numbers and counts fit in int32
}

func i32p(v *int) *int32 {
	if v == nil {
		return nil
	}
	n := i32(*v)
	return &n
}
